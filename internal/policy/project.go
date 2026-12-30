package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var errTarget = errors.New("unverified target")

// Resolve parents and dangling links even when the final file does not exist.
// Cleaning ".." before following a link can inspect a different shell target.
func canonical(cwd, path string) (string, error) {
	if path == "" || cwd == "" || strings.ContainsRune(path, 0) {
		return "", errTarget
	}
	if filepath.Separator == '\\' {
		if path == "/dev/null" || path == "/dev/stdout" || path == "/dev/stderr" {
			return os.DevNull, nil
		}
		// Drive-relative paths, device namespaces and alternate data streams
		// cannot safely be resolved as project-relative names.
		volume := filepath.VolumeName(path)
		if volume != "" && (!filepath.IsAbs(path) || len(volume) != 2) || strings.Contains(path[len(volume):], ":") {
			return "", errTarget
		}
		// As Windows does, a path from the root is on the drive of the directory.
		if volume == "" && os.IsPathSeparator(path[0]) {
			path = filepath.VolumeName(cwd) + path
		}
	}
	if !filepath.IsAbs(path) {
		path = cwd + string(filepath.Separator) + path
	}
	return resolve(path, 0)
}

func resolve(path string, links int) (string, error) {
	if links > 40 {
		return "", errTarget
	}
	volume := filepath.VolumeName(path)
	if filepath.Separator == '\\' && (len(volume) != 2 || volume[1] != ':' || !filepath.IsAbs(path)) {
		return "", errTarget
	}
	dir := volume + string(filepath.Separator)
	parts := strings.Split(filepath.ToSlash(path[len(volume):]), "/")
	for n, part := range parts {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			dir = filepath.Dir(dir)
			continue
		}
		if filepath.Separator == '\\' && (strings.TrimRight(part, " .") != part || !filepath.IsLocal(part)) {
			return "", errTarget
		}
		next := filepath.Join(dir, part)
		info, err := os.Lstat(next)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if filepath.Separator == '\\' && info != nil {
			// Reject junctions and other redirects before following a
			// possibly remote target. Expand NTFS short names even when
			// only a parent exists and the final file is new.
			if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
				return "", errTarget
			}
			if strings.Contains(part, "~") {
				next, err = filepath.EvalSymlinks(next)
				if err != nil {
					return "", err
				}
			}
		}
		if info != nil && info.Mode()&fs.ModeSymlink != 0 {
			dest, err := os.Readlink(next)
			if err != nil {
				return "", err
			}
			if !filepath.IsAbs(dest) {
				dest = dir + "/" + dest
			}
			return resolve(dest+"/"+strings.Join(parts[n+1:], "/"), links+1)
		}
		dir = next
	}
	return dir, nil
}

// An environment file has `env` as a whole dot-separated word after a dot: .env, .env.local,
// prod.env, app.env.local. Templates and source code that loads variables are not secrets.
var (
	envFile     = regexp.MustCompile(`^(?:[^/]*\.)env(?:\.[^/]*)?$|^\.envrc$`)
	envTemplate = regexp.MustCompile(`\.(?:example|sample|template)$`)
	envCode     = regexp.MustCompile(`\.(?:[cm]?[jt]sx?|go|py|rs|rb|java|kt|php|cs|swift|sh)$`)
)

// protectedPath reports whether any component of path names Git metadata,
// dependencies or an environment file.
func protectedPath(path string) bool {
	for part := range strings.SplitSeq(filepath.ToSlash(path), "/") {
		part = strings.ToLower(part)
		if part == ".git" || part == "node_modules" ||
			envFile.MatchString(part) && !envTemplate.MatchString(part) && !envCode.MatchString(part) {
			return true
		}
	}
	return false
}

// Both the given and the resolved path count: a link may hide a protected name.
func (i *inspection) protected(name, path string) bool {
	if !protectedPath(name) && !protectedPath(path) && !secretPath(path) {
		return false
	}
	i.add(Deny, "protected", "Agents do not change the data of Git, installed packages or files with secrets.", path, path)
	return true
}

func inside(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// GitRoot finds the nearest repository without starting a Git subprocess.
func GitRoot(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if info == nil || !info.IsDir() {
		path = filepath.Dir(path)
	}
	for {
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
			return path, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(path)
		if parent == path {
			return "", nil
		}
		path = parent
	}
}

func (i *inspection) git(root string, args ...string) ([]byte, error) {
	// Inspection must not start a repository's configured file monitor.
	cmd := exec.CommandContext(i.ctx, "git", append([]string{"-c", "core.fsmonitor=false"}, args...)...)
	cmd.Dir = root
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_OPTIONAL_LOCKS=0")
	return cmd.Output()
}

// hooksDir returns the hook directory Git uses for the repository.
func (i *inspection) hooksDir(root string) (string, error) {
	path, err := i.git(root, "rev-parse", "--git-path", "hooks")
	if err != nil {
		return "", err
	}
	hooks := strings.TrimSuffix(string(path), "\n")
	if !filepath.IsAbs(hooks) {
		hooks = filepath.Join(root, hooks)
	}
	return hooks, nil
}

// projectHooks reports whether a core.hooksPath value names the project's own
// hooks: the configured directory or Husky's. Git resolves a relative value
// from the top of the working tree. Any other value can turn the hooks off.
func (i *inspection) projectHooks(cwd, value string) (bool, error) {
	root, err := GitRoot(cwd)
	if err != nil || root == "" || value == "" {
		return false, err
	}
	dir, err := canonical(root, value)
	if err != nil {
		return false, nil
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return false, nil
	}
	configured, err := i.hooksDir(root)
	if err != nil {
		return false, err
	}
	for _, own := range []string{configured, filepath.Join(root, ".husky"), filepath.Join(root, ".husky", "_")} {
		if path, err := canonical(root, own); err == nil && path == dir {
			return true, nil
		}
	}
	return false, nil
}

func (i *inspection) gates(cwd string) (bool, error) {
	root, err := GitRoot(cwd)
	if err != nil || root == "" {
		return false, err
	}
	hooks, err := i.hooksDir(root)
	if err != nil {
		return false, err
	}
	for _, path := range []string{"pre-commit", "commit-msg", "pre-push", "pre-merge-commit", ".husky",
		"lint-staged.config.mjs", "lint-staged.config.js", ".lintstagedrc", ".lintstagedrc.json"} {
		dir := hooks
		if strings.HasPrefix(path, ".") || strings.HasPrefix(path, "lint-") {
			dir = root
		}
		if _, err := os.Stat(filepath.Join(dir, path)); err == nil {
			return true, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	return false, nil
}

// target says in which repository a path is, and asks when it is outside of the project.
func (i *inspection) target(path string, deleting bool) (root string, outside bool, err error) {
	if i.project == "" {
		cwd, err := canonical(i.Cwd, i.Cwd)
		if err != nil {
			return "", false, err
		}
		if i.project, err = GitRoot(cwd); err != nil {
			return "", false, err
		}
		if i.project == "" {
			i.project = cwd
		}
	}
	if i.own(path, deleting) {
		return "", false, nil
	}
	if !i.ReadOnly && i.rules.ReadOnly != nil && i.rules.ReadOnly(path) {
		i.add(Deny, "read-only", "The target project is read-only.", path, path)
	}
	root, err = GitRoot(path)
	outside = !inside(path, i.project) && !scratch(path, root)
	if outside {
		i.add(Ask, "outside", "This is outside of the project.", path, path)
	}
	return root, outside, err
}

// scratch is a temporary place that belongs to no repository.
func scratch(path, root string) bool {
	if root != "" {
		return false
	}
	for _, dir := range []string{os.TempDir(), "/tmp"} {
		// On macOS, both are links.
		if real, err := canonical("/", dir); err == nil && inside(path, real) {
			return true
		}
	}
	return false
}

// own protects what keeps the guard working.
func (i *inspection) own(path string, deleting bool) bool {
	if i.logPath(path, deleting) {
		return true
	}
	for _, own := range i.rules.Own {
		real, err := canonical("/", own)
		if err != nil {
			real = own
		}
		// Removing a symlink or its parent disconnects the guard just as
		// effectively as deleting the resolved settings file.
		if inside(path, real) || deleting && (inside(real, path) || real != own && inside(own, path)) {
			i.add(Deny, "self-defense", "Only the user changes what Argos uses to protect the project.", path, path)
			return true
		}
	}
	return false
}

// Logs remain protected even after logging is switched off.
func (i *inspection) logPath(path string, deleting bool) bool {
	name := path
	if filepath.Separator == '\\' {
		name = strings.ToLower(name)
	}
	if strings.Contains(filepath.ToSlash(name)+"/", "/.argos/logs/") ||
		deleting && filepath.Base(name) == ".argos" {
		i.add(Deny, "self-defense", "Only the user changes Argos session logs.", path, path)
		return true
	}
	return false
}

// guards asks about the files that keep the rules of a project running.
func (i *inspection) guards(path, root string) {
	rel, err := filepath.Rel(root, path)
	if root == "" || err != nil {
		return
	}
	rel = filepath.ToSlash(rel)
	if filepath.Separator == '\\' {
		rel = strings.ToLower(rel)
	}
	first, _, _ := strings.Cut(rel, "/")
	switch rel {
	case ".agents", ".agents/hooks.json", ".opencode", ".opencode/plugins", ".opencode/plugins/argos.js":
		i.add(Deny, "self-defense", "Only the user changes agent protection hooks.", path, path)
		return
	}
	if rel == "argos.toml" || first == ".husky" || first == ".githooks" || strings.HasPrefix(rel, ".omp/extensions/argos") ||
		rel == "opencode.json" || rel == "opencode.jsonc" || rel == ".opencode/opencode.json" || rel == ".opencode/opencode.jsonc" ||
		rel == ".github/workflows" || strings.HasPrefix(rel, ".github/workflows/") ||
		rel == ".claude/settings.json" || rel == ".claude/settings.local.json" ||
		rel == ".pi" || rel == ".pi/extensions" || rel == ".pi/extensions/argos.ts" {
		i.add(Ask, "guard-config", "This file keeps the rules of the project running.", path, path)
	}
}

func (i *inspection) write(cwd, name string, text *string) error {
	path, err := canonical(cwd, name)
	if err != nil || path == os.DevNull || i.protected(name, path) {
		return err
	}
	root, _, err := i.target(path, false)
	if err != nil {
		return err
	}
	if !scratch(path, root) {
		i.readOnly("This writes to a file.", path)
	}
	i.access(cwd, name, path, root, "write", text)
	if err := i.create(path, root); err != nil || root == "" {
		return err
	}
	i.guards(path, root)
	data, err := os.ReadFile(filepath.Join(root, "package.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var pkg struct{ Scripts map[string]string }
	if err := json.Unmarshal(data, &pkg); err != nil {
		return err
	}
	for script, source := range pkg.Scripts {
		if !strings.Contains(source, ">") {
			continue
		}
		err := walkShell(source, root, func(cmd command) error {
			for _, dest := range cmd.redirects {
				if dest == "" || cmd.cwd == "" {
					continue
				}
				file, err := canonical(cmd.cwd, dest)
				if err != nil {
					return err
				}
				if file == path {
					i.add(Deny, "generated", "This file is generated. Run instead: npm run "+script, path, path)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (i *inspection) remove(cwd, name string, forced bool) error {
	if name == "" || cwd == "" {
		i.unknown("dynamic-target")
		return nil
	}
	// Unlinking a symlink removes its directory entry, not its referent.
	dir, base := filepath.Split(name)
	if filepath.Separator == '\\' && (!filepath.IsLocal(base) || strings.TrimRight(base, " .") != base || strings.Contains(base, ":")) {
		return errTarget
	}
	parent, err := canonical(cwd, dir+".")
	if err != nil {
		return err
	}
	path := filepath.Join(parent, base)
	if filepath.Separator == '\\' && strings.Contains(base, "~") {
		path, err = canonical(cwd, name)
		if err != nil {
			return err
		}
	}
	// Installed packages come back with one command, but only as a whole.
	if (base != "node_modules" || protectedPath(parent)) && i.protected(name, path) {
		return nil
	}
	root, outside, err := i.target(path, true)
	if err != nil {
		return err
	}
	if !scratch(path, root) {
		i.readOnly("This deletes a file.", path)
	}
	i.guards(path, root)
	i.access(cwd, name, path, root, "delete", nil)
	if root != "" {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files, err := i.git(root, "--literal-pathspecs", "ls-files", "-z", "--", rel)
		if err != nil {
			return err
		}
		if len(files) > 0 {
			first, _, _ := bytes.Cut(files, []byte{0})
			detail := path + " → " + string(first)
			i.add(Ask, "delete-tracked", "This deletes files that are in Git.", detail, path)
			return nil
		}
		if forced && rel != "." {
			_, err = i.git(root, "check-ignore", "-q", "--", rel)
			if err == nil {
				return nil
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 {
				return err
			}
		}
	}
	if forced && !outside {
		i.add(Ask, "delete-untracked", "Git has no copy of what this deletes.", path, path)
	}
	return nil
}
