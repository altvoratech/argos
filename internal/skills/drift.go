package skills

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"iter"

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/docscan"
	"github.com/altvoratech/argos/internal/setup"
)

// One diagnostic index travels with the generated project map. It stores paths
// and document digests, never source contents, a Git history or Souei maps.
// The guard still uses only the original aggregate fingerprint.
const indexPrefix = "\n<!-- argos-inputs-v1:"
const maxIndex = 32 << 20

// Inventory preserves the sorted path order and skips non-documents.
func inputs(r *docscan.Report) iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		docs := r.Documents
		for _, name := range r.Paths {
			digest := ""
			if len(docs) > 0 && docs[0].Path == name {
				digest, docs = docs[0].Digest, docs[1:]
			}
			if !yield(name, digest) {
				return
			}
		}
	}
}

func writeIndex(b *bytes.Buffer, settings []byte, r *docscan.Report) error {
	b.WriteString(indexPrefix)
	encoded := base64.NewEncoder(base64.StdEncoding, b)
	z := zlib.NewWriter(encoded)
	fmt.Fprintf(z, "%x\n", sha256.Sum256(settings))
	size := 65
	for name, digest := range inputs(r) {
		// Inventory paths never contain tab or newline.
		size += len(name) + len(digest) + 2
		if size > maxIndex {
			return fmt.Errorf("project paths exceed the %d MiB diagnostic limit", maxIndex>>20)
		}
		fmt.Fprintf(z, "%s\t%s\n", name, digest)
	}
	if err := z.Close(); err != nil {
		return err
	}
	if err := encoded.Close(); err != nil {
		return err
	}
	b.WriteString(" -->\n")
	return nil
}

func readIndex(data []byte) (string, []byte) {
	_, tail, ok := bytes.Cut(data, []byte(indexPrefix))
	if !ok {
		return "", nil
	}
	encoded, _, ok := bytes.Cut(tail, []byte(" -->\n"))
	if !ok {
		return "", nil
	}
	z, err := zlib.NewReader(base64.NewDecoder(base64.StdEncoding, bytes.NewReader(encoded)))
	if err != nil {
		return "", nil
	}
	defer z.Close()
	data, err = io.ReadAll(io.LimitReader(z, maxIndex+1))
	if err != nil || len(data) > maxIndex {
		return "", nil
	}
	digest, paths, ok := bytes.Cut(data, []byte("\n"))
	if !ok || len(digest) != 64 {
		return "", nil
	}
	return string(digest), paths
}

// ContextChanges explains a stale binding. Missing evidence is not proof of
// file changes: old guides have only the aggregate, and edits break ownership.
func ContextChanges(plan *setup.Plan, r *docscan.Report) ([]string, error) {
	var details []string
	var settingsHash string
	var before []byte
	for _, name := range append(ContextPaths(), GeneratedPath) {
		data, err := plan.ReadLimit(name, maxDocumentSize)
		if err != nil {
			return nil, err
		}
		switch {
		case data == nil:
			details = append(details, "Missing: "+name)
		case !ownedReference(data) || name == GeneratedPath && contextID(data) == "":
			details = append(details, "Edited: "+name+" (preserve local edits before regenerating)")
		case name == projectMap:
			settingsHash, before = readIndex(data)
		}
	}
	if before == nil {
		return append(details, "Per-file baseline unavailable. Refresh the scan to enable detailed comparison."), nil
	}
	settings, err := plan.Read(config.FileName)
	if err != nil {
		return nil, err
	}
	if settings == nil {
		details = append(details, "Missing: "+config.FileName)
	} else if fmt.Sprintf("%x", sha256.Sum256(settings)) != settingsHash {
		details = append(details, "Modified: "+config.FileName)
	}
	// Merge the two sorted inventories without constructing a second path map.
	next, stop := iter.Pull2(inputs(r))
	defer stop()
	name, digest, more := next()
	excluded := 0
	for line := range bytes.Lines(before) {
		path, hash, ok := bytes.Cut(bytes.TrimSuffix(line, []byte("\n")), []byte("\t"))
		old := string(path)
		if !ok || len(hash) != 0 && len(hash) != 64 {
			return []string{"Invalid per-file baseline. Refresh the scan to compare paths."}, nil
		}
		if !docscan.SafePath(old) {
			// Old inventories include installed skill trees. Never print
			// newly excluded paths, or claim these files were deleted.
			excluded++
			continue
		}
		for more && name < old {
			details = append(details, "Added: "+name)
			name, digest, more = next()
		}
		if !more || name != old {
			if settings != nil || old != config.FileName {
				details = append(details, "Removed: "+old)
			}
			continue
		}
		if digest != string(hash) {
			details = append(details, "Modified: "+name)
		}
		name, digest, more = next()
	}
	for more {
		details = append(details, "Added: "+name)
		name, digest, more = next()
	}
	if excluded != 0 {
		details = append(details, fmt.Sprintf("No longer counted as project files: %d (inventory exclusions changed)", excluded))
	}
	if len(details) == 0 {
		details = append(details, "The guide and generated references do not match the same scan.")
	}
	return details, nil
}
