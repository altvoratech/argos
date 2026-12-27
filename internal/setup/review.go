package setup

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"unicode"

	"github.com/altvoratech/argos/internal/config"
)

const (
	maxReviewFiles   = 512
	maxReviewFile    = 2 << 20
	maxReviewBytes   = 16 << 20
	maxReviewArchive = 24 << 20 // base64, paths and metadata
)

// A nil Before means a creation, a nil After means a removal. Empty files
// have non-nil contents and a digest just like every other regular file.
type reviewEntry struct {
	Path   string      `json:"path"`
	Before []byte      `json:"before"`
	Mode   os.FileMode `json:"mode"`
	After  []byte      `json:"after"`
}

func (e reviewEntry) valid() bool {
	if e.Mode != e.Mode.Perm() || e.Before == nil && e.Mode != 0 {
		return false
	}
	if e.After != nil {
		return reviewDocument(e.Path) && len(e.After) == sha256.Size
	}
	// Other skill assets are archive-only: restore never replaces or deletes
	// one. Reject unsafe components before inspecting even a missing path.
	if e.Before == nil || !fs.ValidPath(e.Path) || strings.ContainsAny(e.Path, `\:`) || strings.IndexFunc(e.Path, unicode.IsControl) >= 0 {
		return false
	}
	rest, ok := strings.CutPrefix(e.Path, ".agents/skills/")
	if !ok {
		rest, ok = strings.CutPrefix(e.Path, ".claude/skills/")
	}
	name, sub, found := strings.Cut(rest, "/")
	if !ok || !found || !config.ValidSkillName(name) {
		return false
	}
	for part := range strings.SplitSeq(sub, "/") {
		if strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}

// Bind the checksum to the project and the selected snapshot. It detects
// corruption and mix-ups; the private store is the trust boundary.
func reviewChecksum(root, file string, data []byte) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00", root, file)
	h.Write(data)
	return fmt.Sprintf("%x", h.Sum(nil))
}

func reviewDocument(name string) bool {
	const refs = ".agents/skills/argos/references/"
	switch name {
	case config.FileName, ".agents/skills/argos/SKILL.md", ".agents/skills/argos-reconcile/SKILL.md",
		refs + "project-map.md", refs + "documentation.md", refs + "decisions.md", refs + "recent-changes.md":
		return true
	}
	return false
}

// PlanSetupBackup excludes integrations: project restore may never install or
// remove a Git hook, agent connection or workflow.
func (p *Plan) PlanSetupBackup(store *Plan, file string) error {
	settings := Plan{root: p.root, mask: p.mask}
	for _, f := range p.files {
		if reviewDocument(f.rel) {
			settings.files = append(settings.files, f)
		}
	}
	return settings.PlanReviewBackup(store, file)
}

// PlanReviewBackup creates a new private snapshot, never a rolling backup.
func (p *Plan) PlanReviewBackup(store *Plan, file string) error {
	if p.mask != 0 || store.mask != 0o077 {
		return errors.New("project review requires a private backup store")
	}
	c, err := store.inspect(file, 0)
	if errors.Is(err, ErrTooLarge) || err == nil && (c.before.info != nil || c.after != nil) {
		return fmt.Errorf("%s: %w", file, os.ErrExist)
	}
	if err != nil {
		return err
	}
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	var count, total int
	for _, f := range p.files {
		if f.after == nil && !f.remove {
			continue
		}
		count++
		size := max(len(f.before.data), len(f.after))
		total += size
		if count > maxReviewFiles || size > maxReviewFile || total > maxReviewBytes {
			return ErrTooLarge
		}
		e := reviewEntry{Path: f.rel, Before: f.before.data}
		if f.before.info != nil {
			e.Mode = f.before.info.Mode()
		}
		if !f.remove {
			sum := sha256.Sum256(f.after)
			e.After = sum[:]
		}
		if !e.valid() {
			return fmt.Errorf("%q: not a project review change", f.rel)
		}
		if err := enc.Encode(e); err != nil {
			return err
		}
	}
	if count == 0 {
		return errors.New("no project review changes to back up")
	}
	data.WriteString(reviewChecksum(p.root, file, data.Bytes()))
	if data.Len() > maxReviewArchive {
		return ErrTooLarge
	}
	c.after = data.Bytes()
	return nil
}

// PlanReviewRestore only adds changes once every destination matches the
// snapshot. Apply rechecks those same inputs after the rollback preview.
func (p *Plan) PlanReviewRestore(store *Plan, file string) ([]string, error) {
	if p.mask != 0 || store.mask != 0o077 {
		return nil, errors.New("project review requires a private backup store")
	}
	c, err := store.inspect(file, maxReviewArchive)
	if err != nil {
		return nil, err
	}
	if c.before.info == nil {
		return nil, errors.New("no such project review backup")
	}
	if c.before.info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("backup must be private to the current user")
	}
	invalid := errors.New("invalid review backup for this project")
	data := c.before.data
	end := bytes.LastIndexByte(data, '\n')
	if end <= 0 || string(data[end+1:]) != reviewChecksum(p.root, file, data[:end+1]) {
		return nil, invalid
	}
	// Decode one record at a time so even malformed input stays bounded.
	restore := New(p.root)
	var paths []string
	var total int
	for line := range bytes.SplitSeq(data[:end], []byte{'\n'}) {
		var e reviewEntry
		if json.Unmarshal(line, &e) != nil || !e.valid() || p.lookup(e.Path) != nil || restore.lookup(e.Path) != nil {
			return nil, invalid
		}
		if len(paths) >= maxReviewFiles || len(e.Before) > maxReviewFile || total+len(e.Before) > maxReviewBytes {
			return nil, ErrTooLarge
		}
		f, err := restore.inspect(e.Path, int64(min(maxReviewFile, maxReviewBytes-total)))
		if err != nil {
			return nil, err
		}
		current := f.before.data
		total += max(len(e.Before), len(current))
		if e.After == nil {
			if current != nil {
				return nil, fmt.Errorf("%s already exists; refusing rollback", e.Path)
			}
			f.restoreMode = &e.Mode
		} else {
			sum := sha256.Sum256(current)
			if current == nil || !bytes.Equal(sum[:], e.After) || e.Before != nil && f.before.info.Mode() != e.Mode {
				return nil, fmt.Errorf("%s changed or was removed since the review; refusing rollback", e.Path)
			}
		}
		f.after, f.remove = e.Before, e.Before == nil
		paths = append(paths, e.Path)
	}
	p.files = append(p.files, restore.files...)
	return paths, nil
}
