package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// Neither the preview nor doctor may write trace files or invoke a project
// filesystem monitor.
func inspectGit(root string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "--no-optional-locks", "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Dir, cmd.WaitDelay = root, time.Second
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_TRACE") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	return cmd.Output()
}

// Ignored reports only confirmed ignore matches. Tracked files do not count.
func Ignored(root, file string) bool {
	_, err := inspectGit(root, "check-ignore", "-q", "--", file)
	return err == nil
}

// Ask Git for the effective path, including core.hooksPath and linked worktrees.
func gitHooksDir(root string) (string, error) {
	out, err := inspectGit(root, "rev-parse", "--show-toplevel", "--git-path", "hooks")
	if err != nil {
		return "", errors.New("cannot locate Git hooks; check Git and run from a working tree")
	}
	top, dir, ok := strings.Cut(strings.TrimSuffix(string(out), "\n"), "\n")
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	top, dir = filepath.ToSlash(top), filepath.ToSlash(dir)
	if top != filepath.ToSlash(abs) {
		real, err := filepath.EvalSymlinks(abs)
		if err != nil || top != filepath.ToSlash(real) {
			return "", errors.New("Git hooks require setup at the root of the working tree")
		}
	}
	unsafe := errors.New("Git hooks must be in .git/hooks or a safe project subdirectory; check core.hooksPath")
	if !ok || strings.IndexFunc(dir, unicode.IsControl) >= 0 {
		return "", unsafe
	}
	// Reject traversal before cleaning: a link followed by .. need not refer
	// to the parent we would obtain by lexical normalization.
	if filepath.IsAbs(dir) {
		if rel, local := strings.CutPrefix(dir, top+"/"); local {
			dir = rel
		} else {
			dir = strings.TrimPrefix(dir, filepath.ToSlash(abs)+"/")
		}
	}
	dirClean := filepath.ToSlash(filepath.Clean(dir))
	if !filepath.IsLocal(dirClean) || dirClean == "." {
		return "", unsafe
	}
	for part := range strings.SplitSeq(dir, "/") {
		if part == ".." || strings.EqualFold(part, "node_modules") || strings.EqualFold(part, ".git") && dirClean != ".git/hooks" {
			return "", unsafe
		}
	}
	return dirClean, nil
}

const npmLauncher = "node_modules/@altvoratech/argos/bin/argos.js"

// Git starts both client hooks at the worktree root. Only use a project
// dependency when it provided this executable, never a namesake on PATH.
func hookCommand(plan *Plan, binary string) (string, error) {
	binary = filepath.ToSlash(binary)
	if strings.Contains(binary, "/_npx/") {
		return "", errors.New("Git hooks need a permanent installation, not the npx cache")
	}
	if prefix, _, npm := strings.Cut(binary, "/node_modules/"); npm {
		root, err := filepath.Abs(plan.root)
		if err != nil {
			return "", err
		}
		real, err := filepath.EvalSymlinks(root)
		if err != nil {
			return "", err
		}
		if prefix == filepath.ToSlash(root) || prefix == filepath.ToSlash(real) {
			// Pin the scoped launcher in the preview, not .bin's symlink or
			// the architecture-specific package selected by Node.
			if _, err := plan.inspect(npmLauncher, 1<<20); err != nil {
				return "", err
			}
			if _, err := exec.LookPath(filepath.Join(root, npmLauncher)); err != nil {
				return "", errors.New("cannot run the project's Argos launcher; reinstall @altvoratech/argos")
			}
			return "./" + npmLauncher, nil
		}
		if _, err := os.Stat(filepath.Join(prefix, "package.json")); !errors.Is(err, os.ErrNotExist) {
			return "", errors.New("Git hooks need this project's Argos installation or a global one")
		}
	}
	if !filepath.IsAbs(binary) || strings.IndexFunc(binary, unicode.IsControl) >= 0 {
		return "", errors.New("Git hooks require a safe absolute path to Argos")
	}
	if _, err := exec.LookPath(binary); err != nil {
		return "", errors.New("cannot run Argos at its installed path")
	}
	return "'" + strings.ReplaceAll(binary, "'", `'\''`) + "'", nil
}

type gitHook struct {
	path, script, status string
	file                 *change
}

func inspectHooks(plan *Plan, dir string) ([]gitHook, error) {
	binary, err := os.Executable()
	if err != nil {
		return nil, err
	}
	command, err := hookCommand(plan, binary)
	if err != nil {
		return nil, err
	}
	prefix := "#!/bin/sh\nset -eu\nexec " + command + " verify "
	hooks := []gitHook{
		{path: dir + "/commit-msg", script: prefix + "--message \"$1\"\n"},
		{path: dir + "/pre-push", script: prefix + "--push\n"},
	}
	for i := range hooks {
		h := &hooks[i]
		h.file, err = plan.inspect(h.path, 64<<10)
		switch {
		case errors.Is(err, ErrTooLarge):
			h.status = "custom"
		case err != nil:
			return nil, fmt.Errorf("cannot inspect %s; check the hook path and permissions: %w", h.path, err)
		case h.file.after != nil:
			return nil, fmt.Errorf("%s already has a pending setup change", h.path)
		case h.file.before.info == nil:
			h.status = "missing"
		case filepath.Separator != '\\' && h.file.before.info.Mode()&0o111 == 0:
			h.status = "not executable"
		case string(h.file.before.data) == h.script:
			h.status = "installed"
		default:
			h.status = "custom"
		}
	}
	return hooks, nil
}

// GitHooks reports the two active hooks without evaluating or quoting them.
func GitHooks(root string) ([]string, error) {
	dir, err := gitHooksDir(root)
	if err != nil {
		return nil, err
	}
	hooks, err := inspectHooks(New(root), dir)
	if err != nil {
		return nil, err
	}
	status := make([]string, len(hooks))
	for i, h := range hooks {
		status[i] = h.path + ": " + h.status
	}
	return status, nil
}

// Existing is the error of a file that the project already has. Setup never
// replaces it, and the other choices can still be applied.
type Existing string

func (e Existing) Error() string { return string(e) }

// PlanHooks only creates missing hooks. Inspect both before proposing either:
// even a disabled hook may contain project-specific work that must be kept.
func PlanHooks(plan *Plan, root string) ([]string, error) {
	if plan.root != root {
		return nil, errors.New("Git hooks and setup must use the same project root")
	}
	dir, err := gitHooksDir(root)
	if err != nil {
		return nil, err
	}
	if filepath.Base(dir) == "_" {
		parent := filepath.Dir(dir)
		return nil, Existing(fmt.Sprintf("%s may be generated by Husky; integrate Argos manually in %s/commit-msg and %s/pre-push, preserving existing checks and pre-push input", dir, filepath.ToSlash(parent), filepath.ToSlash(parent)))
	}
	hooks, err := inspectHooks(plan, dir)
	if err != nil {
		return nil, err
	}
	for _, h := range hooks {
		switch h.status {
		case "custom":
			return nil, Existing(h.path + " already exists; integrate Argos manually, preserving existing checks and pre-push input")
		case "not executable":
			return nil, Existing(h.path + " is not executable; review it and enable it manually if intended")
		}
	}
	var paths []string
	for _, h := range hooks {
		if h.status == "missing" {
			h.file.after = []byte(h.script)
			h.file.executable = true
			paths = append(paths, h.path)
		}
	}
	plan.hooksDir = dir
	return paths, nil
}
