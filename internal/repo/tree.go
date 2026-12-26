package repo

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Span is the state before and after what is being verified.
type Span struct {
	// Base is empty when there is nothing before.
	Base string
	// Tip is empty for the index.
	Tip string
}

// Head is the last commit, or empty in a new repository.
func (g Git) Head(ctx context.Context) string { return g.commit(ctx, "HEAD") }

func (g Git) commit(ctx context.Context, rev string) string {
	out, err := g.run(ctx, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// All reads the index as if everything in it were new.
func (g Git) All(ctx context.Context) (Change, error) {
	empty, err := g.run(ctx, "hash-object", "-t", "tree", os.DevNull)
	if err != nil {
		return Change{}, err
	}
	return g.change(ctx, "diff", "--cached", strings.TrimSpace(string(empty)))
}

// Paths lists the files of a commit, or of the index when rev is empty.
func (g Git) Paths(ctx context.Context, rev string) ([]string, error) {
	args := []string{"ls-files", "--cached", "-z"}
	if rev != "" {
		args = []string{"ls-tree", "-r", "-z", "--name-only", rev}
	}
	out, err := g.run(ctx, args...)
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), nil
}

// Read returns what files have in a commit, or in the index when rev is empty.
func (g Git) Read(ctx context.Context, rev string, paths []string) (map[string][]byte, error) {
	var names strings.Builder
	for _, p := range paths {
		if strings.Contains(p, "\n") {
			return nil, fmt.Errorf("the name %q has a line break", p)
		}
		names.WriteString(rev + ":" + p + "\n")
	}
	out, err := g.pipe(ctx, strings.NewReader(names.String()), "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	files := make(map[string][]byte, len(paths))
	for _, p := range paths {
		// "<id> <type> <size>", the content and a line break.
		header, rest, ok := bytes.Cut(out, []byte("\n"))
		fields := strings.Fields(string(header))
		if !ok || len(fields) != 3 {
			return nil, fmt.Errorf("git cat-file: cannot read %s", p)
		}
		size, err := strconv.Atoi(fields[2])
		if err != nil || size >= len(rest) {
			return nil, fmt.Errorf("git cat-file: cannot read %s", p)
		}
		if fields[1] == "blob" {
			files[p] = rest[:size]
		}
		out = rest[size+1:]
	}
	return files, nil
}

// Export writes the files of a commit, or of the index when rev is empty, to a new folder,
// without touching the index or the checkout. The caller removes it.
func (g Git) Export(ctx context.Context, rev string) (string, error) {
	dir, err := os.MkdirTemp("", "argos-tree-")
	if err != nil {
		return "", err
	}
	files := filepath.Join(dir, "files") + string(filepath.Separator)
	index := g
	if rev != "" {
		index.env = []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index")}
		_, err = index.run(ctx, "read-tree", rev)
	}
	if err == nil {
		err = os.Mkdir(files, 0o700)
	}
	if err == nil {
		_, err = index.run(ctx, "checkout-index", "--all", "--prefix="+files)
	}
	if err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// Changed lists what differs from the last commit on the disk, with new files that are not
// ignored and without removed ones.
func (g Git) Changed(ctx context.Context) ([]string, error) {
	var files []string
	commands := [][]string{{"ls-files", "--others", "--exclude-standard", "-z"}}
	if g.Head(ctx) != "" {
		commands = append(commands, []string{"diff", "--name-only", "--no-renames", "--diff-filter=d", "-z", "HEAD"})
	} else {
		commands = append(commands, []string{"ls-files", "--cached", "-z"})
	}
	for _, args := range commands {
		out, err := g.run(ctx, args...)
		if err != nil {
			return nil, err
		}
		if len(out) > 0 {
			files = append(files, strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")...)
		}
	}
	return files, nil
}
