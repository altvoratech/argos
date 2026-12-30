// Package repo reads what is about to enter a Git repository: the index, the commits of a
// push or a range. Everything comes from Git and not from the disk, which may differ.
package repo

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Git runs commands in one checkout. A failure is always an error: what cannot be read must
// not pass as clean.
type Git struct {
	Dir string
	env []string
}

// Open finds the checkout that contains dir.
func Open(ctx context.Context, dir string) (Git, error) {
	out, err := Git{Dir: dir}.run(ctx, "rev-parse", "--show-toplevel")
	return Git{Dir: filepath.FromSlash(strings.TrimSuffix(string(out), "\n"))}, err
}

func (g Git) run(ctx context.Context, args ...string) ([]byte, error) {
	return g.pipe(ctx, nil, args...)
}

func (g Git) pipe(ctx context.Context, input io.Reader, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir, cmd.Stdin = g.Dir, input
	if g.env != nil {
		cmd.Env = append(os.Environ(), g.env...)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// Change is what one commit does, or what the index would do.
type Change struct {
	// Commit is empty for the index.
	Commit  string
	Message string
	// Files has every path touched, including removed ones and both names of a rename.
	Files []string
	// Existing has the paths of Files that were there before.
	Existing []string
	// Present has the paths touched that exist afterwards.
	Present []string
	Added   []Block
}

// Block is a run of added lines.
type Block struct {
	File string
	Line int // Of the first one, from 1.
	Text string
}

// The options fix the format that parse reads, whatever the configuration of the machine or
// of the repository says. --text covers files that .gitattributes hides from diffs.
var format = []string{
	"-U0", "-M", "--text", "--no-color", "--no-ext-diff", "--no-textconv", "--submodule=short",
	"--inter-hunk-context=0", "--src-prefix=a/", "--dst-prefix=b/",
}

// Index reads what the next commit will have.
func (g Git) Index(ctx context.Context) (Change, error) {
	return g.change(ctx, "diff", "--cached")
}

// change completes a command that compares two trees.
func (g Git) change(ctx context.Context, command ...string) (Change, error) {
	var c Change
	diff, err := g.run(ctx, slices.Concat(command, format, []string{"-p"})...)
	if err != nil {
		return c, err
	}
	c.Added, c.Present = parse(diff)
	names, err := g.run(ctx, slices.Concat(command, []string{"--name-status", "--no-renames", "-z"})...)
	if err != nil {
		return c, err
	}
	// Status and path alternate, each with a NUL after it.
	fields := strings.Split(string(names), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		c.Files = append(c.Files, fields[i+1])
		if fields[i] != "A" {
			c.Existing = append(c.Existing, fields[i+1])
		}
	}
	return c, nil
}

// Push reads the commits that a pre-push hook announces in its input, one line per
// reference: local name, local id, remote name and remote id. Zeros mean that it does not exist.
func (g Git) Push(ctx context.Context, input io.Reader) ([]Change, []Span, error) {
	refs, err := io.ReadAll(input)
	if err != nil {
		return nil, nil, err
	}
	var changes []Change
	var spans []Span
	seen := map[string]bool{}
	for line := range strings.Lines(string(refs)) {
		fields := strings.Fields(line)
		if len(fields) != 4 {
			return nil, nil, fmt.Errorf("unexpected line in the input of pre-push: %q", line)
		}
		local, remote := fields[1], fields[3]
		if strings.Trim(local, "0") == "" {
			continue // Removes a remote branch.
		}
		revs := []string{local, "--not", "--remotes"}
		// Nobody may have fetched the remote commit. Git then refuses the push by itself.
		base := g.commit(ctx, remote)
		if base != "" {
			revs = append(revs, remote)
		}
		found, err := g.commits(ctx, seen, revs...)
		if err != nil {
			return nil, nil, err
		}
		if len(found) == 0 {
			continue
		}
		changes = append(changes, found...)
		if base == "" {
			// The most recent commit that some remote branch already has.
			edge, err := g.run(ctx, "rev-list", "--boundary", local, "--not", "--remotes", "--")
			if err != nil {
				return nil, nil, err
			}
			for id := range strings.FieldsSeq(string(edge)) {
				if known, ok := strings.CutPrefix(id, "-"); ok {
					base = known
					break
				}
			}
		}
		spans = append(spans, Span{base, local})
	}
	return changes, spans, nil
}

// Range reads the commits of "base..tip".
func (g Git) Range(ctx context.Context, revs string) ([]Change, Span, error) {
	base, tip, ok := strings.Cut(revs, "..")
	if !ok || base == "" || tip == "" || strings.HasPrefix(tip, ".") || strings.HasPrefix(tip, "-") || strings.HasPrefix(base, "-") {
		return nil, Span{}, fmt.Errorf("invalid range %q: use base..tip", revs)
	}
	// Git announces a first push with a null object ID. There is no base
	// tree and the root commit is part of the range.
	if (len(base) == 40 || len(base) == 64) && strings.Trim(base, "0") == "" {
		changes, err := g.commits(ctx, map[string]bool{}, tip)
		return changes, Span{Tip: tip}, err
	}
	changes, err := g.commits(ctx, map[string]bool{}, base+".."+tip)
	if err != nil {
		return nil, Span{}, err
	}
	// The base may have moved on. What it gained since then is not part of the change.
	if common, err := g.run(ctx, "merge-base", base, tip); err == nil {
		base = strings.TrimSpace(string(common))
	}
	return changes, Span{base, tip}, nil
}

// commits reads each commit on its own: a secret removed later is still published.
func (g Git) commits(ctx context.Context, seen map[string]bool, revs ...string) ([]Change, error) {
	list, err := g.run(ctx, slices.Concat([]string{"rev-list", "--reverse"}, revs, []string{"--"})...)
	if err != nil {
		return nil, err
	}
	var changes []Change
	for _, id := range strings.Fields(string(list)) {
		if seen[id] {
			continue
		}
		seen[id] = true
		// For a merge, only what differs from the automatic result: the rest was already in
		// the commits that it joins.
		c, err := g.change(ctx, "show", "--format=", "--no-show-signature", "--no-notes", "--remerge-diff", id)
		if err != nil {
			return nil, err
		}
		message, err := g.run(ctx, "show", "-s", "--no-show-signature", "--no-notes", "--format=%B", id)
		if err != nil {
			return nil, err
		}
		c.Commit, c.Message = id, string(message)
		changes = append(changes, c)
	}
	return changes, nil
}
