package docscan

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/altvoratech/argos/internal/policy"
)

// ChangeSet keeps the four comparisons independent. Paths describes the working
// tree now; a comparison may also name removed files and both sides of a rename.
type ChangeSet struct {
	Paths, Committed, Staged, Unstaged, Untracked []string
	Base, Head                                    string
	Git                                           bool
}

// Paths is the inventory alone, without inspecting history or comparing contents.
func Paths(ctx context.Context, root string) ([]string, error) {
	set, err := scanPaths(ctx, root, "", false)
	return set.Paths, err
}

// Changes compares since (by default HEAD's first parent) to HEAD, then reports
// changes in the index and working tree even when the repository has no commits.
func Changes(ctx context.Context, root, since string) (ChangeSet, error) {
	return scanPaths(ctx, root, since, true)
}

var (
	errSince = errors.New("the base revision must name a commit in this checkout")
	errGit   = errors.New("cannot read Git project changes")
)

func scanPaths(ctx context.Context, root, since string, changes bool) (ChangeSet, error) {
	var set ChangeSet
	if err := ctx.Err(); err != nil {
		return set, err
	}
	root, err := filepath.Abs(root)
	if err != nil || !realDir(root) {
		return set, errors.New("the project must be a directory without symbolic links")
	}
	top, err := policy.GitRoot(root)
	if err != nil {
		return set, errGit
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return set, err
	}
	defer dir.Close()
	if top == "" {
		if since != "" {
			return set, errSince
		}
		err = fs.WalkDir(dir.FS(), ".", func(name string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if name != "." && !SafePath(name) {
				if d.IsDir() {
					return fs.SkipDir
				}
			} else if d.Type().IsRegular() {
				set.Paths = append(set.Paths, name)
			}
			return ctx.Err()
		})
	} else {
		meta, e := os.Lstat(filepath.Join(top, ".git"))
		if e != nil || !meta.IsDir() && !meta.Mode().IsRegular() {
			return set, errGit
		}
		set.Git = true
		g := newScanGit(ctx, root, top)
		err = g.files(dir, &set, changes)
		if err == nil && changes {
			err = g.deltas(&set, since)
		}
	}
	if err != nil {
		return ChangeSet{}, err
	}
	set.Paths = sortedPaths(set.Paths)
	return set, nil
}

func realDir(name string) bool {
	if parent := filepath.Dir(name); parent != name && !realDir(parent) {
		return false
	}
	info, err := os.Lstat(name)
	return err == nil && info.IsDir()
}

func sortedPaths(names []string) []string {
	slices.Sort(names)
	return slices.Compact(names)
}

// Keep Git's own exclusions in effect for untracked files. Prune common large
// directories during discovery too, rather than collecting their names first.
var excludedDirs = []string{
	".git", ".argos", "node_modules", "binaries", "build", "dist", "target", "coverage",
	".cache", ".next", ".nuxt", ".turbo", ".venv", "__pycache__", "souei/out", "project-map/out",
	".agents/skills", ".claude/skills", ".zread/wiki/versions",
}

var privateFile = regexp.MustCompile(`(?:^|\.)env(?:\.|$)|^\.envrc(?:\.|$)|^id_(?:rsa|dsa|ecdsa|ed25519)(?:\.|$)|` +
	`\.(?:pem|key|p12|pfx|jks|p8|argos-backup|tfstate(?:\.backup)?)$|` +
	`(?:^|[._-])(?:credentials?|secrets?|tokens?|passwords?|service[-_]account|api[-_]key)` +
	`(?:$|(?:[._-].*)?\.(?:json|ya?ml|toml|txt|ini|xml|csv|conf|properties|local|bak)$)`)

// SafePath checks a project-relative name, including paths from external maps.
// It does not establish that the file exists or that it is safe to open.
func SafePath(name string) bool {
	if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, `\:`) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	name = strings.ToLower(name)
	for _, dir := range excludedDirs {
		if name == dir || strings.HasPrefix(name, dir+"/") || strings.HasSuffix(name, "/"+dir) || strings.Contains(name, "/"+dir+"/") {
			return false
		}
	}
	for part := range strings.SplitSeq(name, "/") {
		switch part {
		case ".ssh", ".aws", ".gnupg", ".kube", ".docker", ".azure", ".terraform", ".npmrc", ".pypirc", ".netrc", ".pgpass", ".git-credentials", "auth.json", "kubeconfig":
			return false
		}
		if privateFile.MatchString(part) {
			return false
		}
	}
	return true
}

type scanGit struct {
	ctx  context.Context
	root string
	env  []string
	opts []string
}

func newScanGit(ctx context.Context, root, top string) scanGit {
	// A hook may have inherited a completely different index or work tree.
	env := slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "GIT_") })
	env = append(env, "GIT_DIR="+filepath.Join(top, ".git"), "GIT_WORK_TREE="+top,
		"GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=", "GIT_NO_REPLACE_OBJECTS=1")
	return scanGit{ctx, root, env, []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull, "-c", "diff.autoRefreshIndex=false"}}
}

func (g scanGit) run(args ...string) (string, error) {
	cmd := exec.CommandContext(g.ctx, "git", append(g.opts, args...)...)
	cmd.Dir, cmd.Env = g.root, g.env
	var out, warnings strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &warnings
	// Git may skip unreadable directories or broken refs with only a warning.
	// Do not expose command lines, stderr or user-supplied revisions in reports.
	if err := cmd.Run(); err != nil || warnings.Len() != 0 {
		if g.ctx.Err() != nil {
			return "", g.ctx.Err()
		}
		return "", errGit
	}
	return out.String(), nil
}

func (g scanGit) files(dir *os.Root, set *ChangeSet, changes bool) error {
	args := []string{"ls-files", "-zt", "--cached", "--others", "--exclude-standard"}
	for _, d := range excludedDirs {
		args = append(args, "--exclude="+d+"/")
	}
	out, err := g.run(append(args, "--", ".")...)
	if err != nil {
		return err
	}
	parents := make(map[string]bool)
	for entry := range strings.SplitSeq(out, "\x00") {
		if err := g.ctx.Err(); err != nil {
			return err
		}
		if len(entry) < 3 || !SafePath(entry[2:]) {
			continue
		}
		name := entry[2:]
		regular, err := regularPath(dir, name, parents)
		if err != nil {
			return err
		}
		if regular {
			set.Paths = append(set.Paths, name)
			if changes && entry[0] == '?' {
				set.Untracked = append(set.Untracked, name)
			}
		}
	}
	set.Untracked = sortedPaths(set.Untracked)
	return nil
}

// Tracked paths survive deletions and even a directory replaced by a link.
// Lstat on the leaf alone would follow that link. Check each parent once.
func regularPath(dir *os.Root, name string, parents map[string]bool) (bool, error) {
	for i := range len(name) {
		if name[i] != '/' {
			continue
		}
		part := name[:i]
		ok, seen := parents[part]
		if !seen {
			info, err := dir.Lstat(part)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return false, err
			}
			ok = err == nil && info.IsDir()
			parents[part] = ok
		}
		if !ok {
			return false, nil
		}
	}
	info, err := dir.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil && info.Mode().IsRegular(), err
}

func (g scanGit) deltas(set *ChangeSet, since string) error {
	// Even a names-only worktree diff can run a clean/process filter to
	// compare a file with the index. Disable the configured drivers by key.
	keys, err := g.run("config", "--name-only", "-z", "--list")
	if err != nil {
		return err
	}
	for key := range strings.SplitSeq(keys, "\x00") {
		if !strings.HasPrefix(key, "filter.") {
			continue
		}
		if strings.ContainsRune(key, '=') {
			return errGit
		}
		switch {
		case strings.HasSuffix(key, ".process"), strings.HasSuffix(key, ".clean"):
			g.opts = append(g.opts, "-c", key+"=")
		case strings.HasSuffix(key, ".required"):
			g.opts = append(g.opts, "-c", key+"=false")
		}
	}
	rev, err := g.run("rev-list", "--parents", "-1", "HEAD", "--")
	if err != nil {
		// Distinguish an unborn branch from a broken HEAD or missing objects.
		ref, e := g.run("symbolic-ref", "HEAD")
		if e != nil || !strings.HasPrefix(ref, "refs/heads/") {
			return err
		}
		refs, e := g.run("for-each-ref", "--format=%(refname)", "--", strings.TrimSpace(ref))
		if e != nil || refs != "" {
			return err
		}
	} else {
		ids := strings.Fields(rev)
		if len(ids) == 0 {
			return errGit
		}
		set.Head = ids[0]
		if len(ids) > 1 {
			set.Base = ids[1]
		}
	}
	if since != "" {
		if set.Head == "" || strings.HasPrefix(since, "-") || strings.ContainsAny(since, "\x00\r\n:") || strings.Contains(since, "..") {
			return errSince
		}
		base, err := g.run("rev-parse", "--verify", "--end-of-options", since+"^{commit}")
		if err != nil {
			return errSince
		}
		set.Base = strings.TrimSpace(base)
	}
	if set.Head != "" {
		if set.Base == "" {
			set.Committed, err = g.diff("diff-tree", "-r", "--root", "--no-commit-id", set.Head)
		} else {
			set.Committed, err = g.diff("diff", set.Base, set.Head)
		}
		if err != nil {
			return err
		}
	}
	set.Staged, err = g.diff("diff", "--cached")
	if err != nil {
		return err
	}
	set.Unstaged, err = g.diff("diff")
	return err
}

func (g scanGit) diff(args ...string) ([]string, error) {
	out, err := g.run(append(args, "--name-only", "--no-renames", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all", "--relative", "-z", "--", ".")...)
	if err != nil {
		return nil, err
	}
	var names []string
	for name := range strings.SplitSeq(out, "\x00") {
		if SafePath(name) {
			names = append(names, name)
		}
	}
	return sortedPaths(names), nil
}
