package docscan

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func putChangeFile(t *testing.T, root, name, content string) {
	t.Helper()
	file := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func changeRepo(t *testing.T) (string, func(...string) string) {
	t.Helper()
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "GIT_") })
		cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v: %s", args[0], err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.com")
	return root, git
}

func wantNames(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestChangesAcrossSnapshots(t *testing.T) {
	root, git := changeRepo(t)
	for _, name := range []string{"kept.md", "remove.md", "docs/old name.md", "gone.go", "docs/todo.md", ".env", "credentials.json", "binaries/main"} {
		putChangeFile(t, root, name, name)
	}
	git("add", "-f", ".")
	read := func(since string) ChangeSet {
		t.Helper()
		got, err := Changes(t.Context(), root, since)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	unborn := read("")
	if !unborn.Git || unborn.Base != "" || unborn.Head != "" {
		t.Fatalf("unexpected unborn checkout: %+v", unborn)
	}
	wantNames(t, unborn.Staged, "docs/old name.md", "docs/todo.md", "gone.go", "kept.md", "remove.md")
	wantNames(t, unborn.Committed)
	git("commit", "-qm", "initial")
	first := git("rev-parse", "HEAD")
	initial := read("")
	if initial.Head != first || initial.Base != "" {
		t.Fatalf("unexpected initial range: %+v", initial)
	}
	wantNames(t, initial.Committed, unborn.Staged...)
	git("rm", "-q", "remove.md")
	git("commit", "-qm", "remove")
	second := git("rev-parse", "HEAD")
	git("mv", "docs/old name.md", "docs/renamed.md")
	git("commit", "-qm", "rename")
	git("mv", "docs/renamed.md", "docs/staged.md")
	putChangeFile(t, root, "docs/todo.md", "staged")
	git("add", "docs/todo.md")
	putChangeFile(t, root, "docs/todo.md", "further edits")
	if err := os.Remove(filepath.Join(root, "gone.go")); err != nil {
		t.Fatal(err)
	}
	putChangeFile(t, root, ".gitignore", "ignored.md\n")
	putChangeFile(t, root, "ignored.md", "ignored")
	putChangeFile(t, root, "docs/untracked.md", "new")
	putChangeFile(t, root, ".env.production", "private")
	got := read("")
	if !got.Git || got.Base != second || got.Head != git("rev-parse", "HEAD") {
		t.Fatalf("wrong comparison: %+v", got)
	}
	wantNames(t, got.Paths, ".gitignore", "docs/staged.md", "docs/todo.md", "docs/untracked.md", "kept.md")
	wantNames(t, got.Untracked, ".gitignore", "docs/untracked.md")
	wantNames(t, got.Committed, "docs/old name.md", "docs/renamed.md")
	wantNames(t, got.Staged, "docs/renamed.md", "docs/staged.md", "docs/todo.md")
	wantNames(t, got.Unstaged, "docs/todo.md", "gone.go")
	full := read("HEAD~2")
	if full.Base != first {
		t.Fatalf("expected %s as base, got %s", first, full.Base)
	}
	wantNames(t, full.Committed, "docs/old name.md", "docs/renamed.md", "remove.md")
	wantNames(t, full.Staged, got.Staged...)
	wantNames(t, full.Unstaged, got.Unstaged...)
	wantNames(t, full.Untracked, got.Untracked...)
	subset, err := Changes(t.Context(), filepath.Join(root, "docs"), "")
	if err != nil {
		t.Fatal(err)
	}
	wantNames(t, subset.Paths, "staged.md", "todo.md", "untracked.md")
	wantNames(t, subset.Committed, "old name.md", "renamed.md")
	wantNames(t, subset.Unstaged, "todo.md")
}

func TestChangesNoCheckout(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{".agents/skills/user/SKILL.md", "dir.md", "dir/test.md", "source.go", "node_modules/x.md", "souei/out/x.md", "project-map/out/x.md", ".agents/skills/argos/SKILL.md", ".agents/skills/argos-reconcile/SKILL.md", ".argos/decision.md", ".env", "aws/CREDENTIALS", "ssh/id_ed25519", "keys/private.key"} {
		putChangeFile(t, root, name, "text")
	}
	set, err := Changes(t.Context(), root, "")
	if err != nil || set.Git {
		t.Fatalf("expected a plain project: %+v, %v", set, err)
	}
	wantNames(t, set.Paths, "dir.md", "dir/test.md", "source.go")
	wantNames(t, set.Untracked)
	if _, err := Changes(t.Context(), root, "HEAD"); err == nil {
		t.Fatal("a Git base cannot apply to an unversioned project")
	}
}

func TestPathsRejectLinks(t *testing.T) {
	root, git := changeRepo(t)
	putChangeFile(t, root, "sub/doc.md", "old")
	putChangeFile(t, root, "other/doc.md", "target")
	git("add", ".")
	if err := os.Rename(filepath.Join(root, "sub"), filepath.Join(root, "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(root, "sub")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink("other/doc.md", filepath.Join(root, "alias.md")); err != nil {
		t.Fatal(err)
	}
	names, err := Paths(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	wantNames(t, names, "moved/doc.md", "other/doc.md")
	if _, err := Paths(t.Context(), filepath.Join(root, "sub")); err == nil {
		t.Fatal("followed a linked root")
	}
}

func TestChangesFailures(t *testing.T) {
	root, git := changeRepo(t)
	putChangeFile(t, root, "file.md", "text")
	git("add", ".")
	git("commit", "-qm", "initial")
	for _, since := range []string{"--help", "--output=unsafe", "HEAD..HEAD", "unknown-ref", "HEAD:file.md", "HEAD\x00"} {
		if _, err := Changes(t.Context(), root, since); err == nil || strings.Contains(err.Error(), since) {
			t.Errorf("bad revision accepted or echoed: %q (%v)", since, err)
		}
	}
	git("update-ref", "-d", "HEAD")
	putChangeFile(t, root, ".git/"+git("symbolic-ref", "HEAD"), strings.Repeat("a", 40)+"\n")
	if _, err := Changes(t.Context(), root, ""); err == nil {
		t.Fatal("missing commit treated as an unborn branch")
	}
	putChangeFile(t, root, ".git/"+git("symbolic-ref", "HEAD"), "broken\n")
	if _, err := Changes(t.Context(), root, ""); err == nil {
		t.Fatal("damaged branch treated as an unborn branch")
	}
	putChangeFile(t, root, ".git/index", "broken")
	if _, err := Paths(t.Context(), root); err == nil {
		t.Fatal("unreadable index treated as clean")
	}
}

func TestChangesDoNotRunGitDriversOrWriteIndex(t *testing.T) {
	root, git := changeRepo(t)
	putChangeFile(t, root, ".gitattributes", "*.md filter=local diff=local\n")
	putChangeFile(t, root, "doc.md", "before")
	git("add", ".")
	git("commit", "-qm", "initial")
	for _, key := range []string{"core.fsmonitor", "diff.external", "diff.local.textconv", "filter.local.clean", "filter.local.process"} {
		git("config", key, "touch driver-ran; exit 1")
	}
	git("config", "filter.local.required", "true")
	putChangeFile(t, root, "doc.md", "edited")
	t.Setenv("GIT_DIR", filepath.Join(root, "elsewhere"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(root, "not-the-index"))
	index := func() []byte {
		data, err := os.ReadFile(filepath.Join(root, ".git/index"))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	before := index()
	got, err := Changes(t.Context(), root, "")
	if err != nil {
		t.Fatal(err)
	}
	wantNames(t, got.Unstaged, "doc.md")
	if _, err := os.Stat(filepath.Join(root, "driver-ran")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a Git driver ran")
	}
	if !bytes.Equal(before, index()) {
		t.Fatal("scan rewrote the index")
	}
}

func TestSafePathRejectsUnsafeNames(t *testing.T) {
	for _, name := range []string{
		"", ".", "../escape", "docs/../bad", "/root", `C:\\outside`, "a\nb", "a\x00b", "a//b",
		"docs/.Git/config", "docs/.AWS/config", "docs/.env.local", "app.env.prod", "docs/file.p12",
		"docs/.npmrc", "docs/secret.json", "docs/.git-credentials", "a/secrets.yaml", "service-account.json",
		"local/credentials.prod.json", "client_secret_app.json", "a/.agents/skills/argos/a.md", "project-map/out/a",
		"dist/output", "pkg/node_modules/lib", ".agents/skills/argos-user/SKILL.md",
		".claude/skills/external/README.md", ".zread/wiki/versions/old/guide.md",
	} {
		if SafePath(name) {
			t.Errorf("unsafe name: %q", name)
		}
	}
	for _, name := range []string{".github/workflows/build.yml", "policy/secret.go", "docs/credentials.md", "docs/building.md", "docs/nested name.md", "docs/skills/guide.md"} {
		if !SafePath(name) {
			t.Errorf("lost project file: %q", name)
		}
	}
}
