package setup_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/altvoratech/argos/internal/cli"
	"github.com/altvoratech/argos/internal/setup"
)

// The installed scripts invoke this executable. Run the real verify command
// in that process so Git supplies the message file and pre-push pipe itself.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "verify" {
		if err := cli.Run(os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type hookRepo struct {
	*testing.T
	root string
}

func newHookRepo(t *testing.T) hookRepo {
	t.Helper()
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	r := hookRepo{t, t.TempDir()}
	r.git("", "init", "--template=", "-q", "-b", "main")
	return r
}

func (r hookRepo) git(blocked string, args ...string) {
	r.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.root
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_SYSTEM=" + os.DevNull, "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.org", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.org",
		"GORACE=atexit_sleep_ms=0",
	}
	out, err := cmd.CombinedOutput()
	if blocked == "" && err != nil || blocked != "" && (err == nil || !strings.Contains(string(out), blocked)) {
		r.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (r hookRepo) write(rel, data string, mode os.FileMode) string {
	r.Helper()
	file := filepath.Join(r.root, rel)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		r.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(data), mode); err != nil {
		r.Fatal(err)
	}
	return file
}

func (r hookRepo) status(dir, commit, push string) {
	r.Helper()
	got, err := setup.GitHooks(r.root)
	want := []string{dir + "/commit-msg: " + commit, dir + "/pre-push: " + push}
	if err != nil || !slices.Equal(got, want) {
		r.Fatalf("hook status: %v, %v; want %v", got, err, want)
	}
}

func (r hookRepo) plan(paths ...string) *setup.Plan {
	r.Helper()
	p := setup.New(r.root)
	got, err := setup.PlanHooks(p, r.root)
	if err != nil || !slices.Equal(got, paths) || paths == nil && got != nil {
		r.Fatalf("planned %v, %v; want %v", got, err, paths)
	}
	return p
}

func TestGitHooksVerifyMessageAndOutgoingCommits(t *testing.T) {
	r := newHookRepo(t)
	const config = `version = 1
[verify]
secrets = false
[[verify.forbid]]
name = "draft"
pattern = "^unfinished$"
message = "Finish this first."
`
	r.write("argos.toml", config, 0o600)
	r.write("notes", "unfinished\n", 0o600)
	r.git("", "add", "notes")
	p := r.plan(".git/hooks/commit-msg", ".git/hooks/pre-push")
	r.status(".git/hooks", "missing", "missing")
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	r.status(".git/hooks", "installed", "installed")
	r.git("forbid/draft", "commit", "-qm", "draft")
	r.git("", "commit", "-qm", "draft\n\nArgos-Allow: forbid/draft - temporary review example")

	// A new rule catches only the outgoing commit, not the now-clean index.
	remote := t.TempDir()
	r.git("", "init", "-q", "--bare", "--template=", remote)
	r.write("argos.toml", strings.Replace(config, "draft", "release", 1), 0o600)
	r.git("forbid/release", "push", remote, "main")
	r.write("argos.toml", config, 0o600)
	r.git("", "push", remote, "main")
}

func TestGitHooksKeepCustomAndDisabledHooks(t *testing.T) {
	r := newHookRepo(t)
	const dir = "team's hooks"
	r.git("", "config", "core.hooksPath", filepath.Join(r.root, dir))
	const custom = "#!/bin/sh\necho private-command > executed\n"
	push := r.write(dir+"/pre-push", custom, 0o700)
	before, err := os.Stat(push)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_TRACE", filepath.Join(r.root, "trace"))
	r.status(dir, "missing", "custom")
	p := setup.New(r.root)
	if _, err := setup.PlanHooks(p, r.root); err == nil || !strings.Contains(err.Error(), "pre-push") || strings.Contains(err.Error(), "private-command") {
		t.Fatalf("custom hook conflict: %v", err)
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{dir + "/commit-msg", "executed", "trace"} {
		if _, err := os.Stat(filepath.Join(r.root, rel)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected output %s: %v", rel, err)
		}
	}
	after, err := os.Stat(push)
	if err != nil || !os.SameFile(before, after) || after.Mode() != before.Mode() {
		t.Fatalf("custom hook changed: %v", err)
	}
	if data, err := os.ReadFile(push); err != nil || string(data) != custom {
		t.Fatalf("custom hook contents changed: %v", err)
	}
	if err := os.Chmod(push, 0o600); err != nil {
		t.Fatal(err)
	}
	if filepath.Separator == '\\' {
		r.status(dir, "missing", "custom")
	} else {
		r.status(dir, "missing", "not executable")
	}
	if _, err := setup.PlanHooks(setup.New(r.root), r.root); err == nil {
		t.Fatal("accepted a disabled custom hook")
	}
}

func TestGitHooksRespectProjectDirectoryAndPreview(t *testing.T) {
	r := newHookRepo(t)
	const dir = ".team/hooks"
	r.git("", "config", "core.hooksPath", dir)
	p := r.plan(dir+"/commit-msg", dir+"/pre-push")
	r.git("", "config", "core.hooksPath", ".elsewhere")
	if err := p.Apply(); err == nil {
		t.Fatal("installed hooks after core.hooksPath changed")
	}
	r.git("", "config", "core.hooksPath", dir)
	if err := r.plan(dir+"/commit-msg", dir+"/pre-push").Apply(); err != nil {
		t.Fatal(err)
	}
	commit := filepath.Join(r.root, dir, "commit-msg")
	before, err := os.Stat(commit)
	if err != nil || before.Mode()&0o400 == 0 || filepath.Separator != '\\' && before.Mode()&0o100 == 0 {
		t.Fatalf("commit-msg not readable and executable: %v", err)
	}
	if err := r.plan().Apply(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(r.root, dir, "pre-push")); err != nil {
		t.Fatal(err)
	}
	if err := r.plan(dir + "/pre-push").Apply(); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(commit)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("replaced an unchanged hook: %v", err)
	}
	r.status(dir, "installed", "installed")
}

func TestGitHooksRejectUnsafeAndHuskyPaths(t *testing.T) {
	r := newHookRepo(t)
	outside := t.TempDir()
	setup.DirLink(t, outside, filepath.Join(r.root, "linked"))
	for _, dir := range []string{outside, "../external", ".", ".git/refs", "node_modules/hooks", "linked", ".husky/_"} {
		r.git("", "config", "core.hooksPath", dir)
		_, err := setup.PlanHooks(setup.New(r.root), r.root)
		if err == nil || dir == ".husky/_" && !strings.Contains(err.Error(), ".husky/pre-push") {
			t.Errorf("core.hooksPath %q: %v", dir, err)
		}
	}
}
