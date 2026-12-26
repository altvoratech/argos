package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Assembled here so that this file does not look like a leak to the tool it tests.
var (
	token    = "ghp_" + "ab1defGh7jklMn2pqrStuv8xyzO1234567z9"
	database = "postgres://admin:" + "kR7segredo123@db.host/app"
)

type gitRepo struct{ t *testing.T }

func newRepo(t *testing.T, rules string) gitRepo {
	t.Helper()
	project(t, "version=1\n[verify]\n"+rules)
	for _, v := range []string{"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM"} {
		t.Setenv(v, os.DevNull)
	}
	r := gitRepo{t}
	r.git("init", "-q", "-b", "main")
	r.git("config", "user.email", "a@b")
	r.git("config", "user.name", "t")
	r.git("add", ".")
	r.git("commit", "-qm", "start")
	return r
}

func (r gitRepo) git(args ...string) string {
	r.t.Helper()
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r gitRepo) write(name, text string) {
	r.t.Helper()
	os.MkdirAll(filepath.Dir(name), 0o755)
	if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", "-A")
}

// broken runs verify and returns "rule file:line" of each finding.
func (r gitRepo) broken(args ...string) []string {
	r.t.Helper()
	out, err := output(r.t, append([]string{"verify", "--json"}, args...)...)
	var status Status
	if err != nil && !errors.As(err, &status) {
		r.t.Fatalf("verify %v: %v", args, err)
	}
	var result struct {
		OK       bool
		Findings []struct {
			Rule, File, Commit, Message string
			Line                        int
		}
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		r.t.Fatalf("%v: %s", err, out)
	}
	if result.OK != (err == nil) || result.OK != (len(result.Findings) == 0) {
		r.t.Fatalf("the exit code and the result disagree: %v %s", err, out)
	}
	if strings.Contains(out, token) || strings.Contains(out, "kR7segredo123") {
		r.t.Fatalf("the output shows the secret: %s", out)
	}
	found := []string{}
	for _, f := range result.Findings {
		found = append(found, strings.TrimSuffix(fmt.Sprintf("%s %s:%d", f.Rule, f.File, f.Line), ":0"))
	}
	return found
}

func (r gitRepo) expect(got []string, want ...string) {
	r.t.Helper()
	if !slices.Equal(got, want) {
		r.t.Errorf("found %q, want %q", got, want)
	}
}

// The cases that a guard of another project let through.
func TestVerifySecrets(t *testing.T) {
	r := newRepo(t, "")
	reset := func() { r.git("reset", "-q", "--hard") }

	r.write("a.js", "one\ntwo\nt = '"+token+"'\n")
	r.expect(r.broken(), "secrets/github-pat a.js:3")
	reset()
	r.write("README.md", database+"\n")
	r.expect(r.broken(), "secrets/database-url-password README.md:1")
	reset()
	r.write("big.js", strings.Repeat(strings.Repeat("a", 99)+"\n", 20000)+token+"\n")
	r.expect(r.broken(), "secrets/github-pat big.js:20001")
	reset()
	r.write("ação com espaço.js", token+"\n")
	r.expect(r.broken(), "secrets/github-pat ação com espaço.js:1")
	reset()
	r.write(".gitattributes", "*.html -diff\n")
	r.write("page.html", token+"\n")
	r.expect(r.broken(), "secrets/github-pat page.html:1")
	reset()
	// A line that looks like the header of another file.
	r.write("notes.txt", "++ b/other.txt\n"+token+"\n")
	r.expect(r.broken(), "secrets/github-pat notes.txt:2")
	reset()

	r.write("config/.env.example", "KEY=\nOTHER=\nMORE=\n")
	r.expect(r.broken())
	r.git("commit", "-qm", "example")
	r.git("mv", "config/.env.example", "config/.env")
	r.expect(r.broken(), "secrets/file-name config/.env")
	r.git("commit", "-qm", "leak")
	r.git("rm", "-q", "config/.env")
	r.expect(r.broken()) // Removing it is the solution.
	reset()

	r.write("docs.md", "postgres://user:password@db.example.com/app postgres://u:kR7segredo123@localhost:5432/app postgres://u:${PASSWORD}@db/app postgres://postgres.[ref]:[password]@pooler.example.com/postgres\n")
	r.write("ok.js", "t = '"+token+"' // gitleaks:allow\n")
	r.expect(r.broken())
	reset()

	// A file of somebody else cannot receive the comment.
	message := filepath.Join(t.TempDir(), "message")
	os.WriteFile(message, []byte("docs: x\n\nArgos-Allow: secrets/github-pat - example of the vendor\n"), 0o600)
	r.write("vendor.md", token+"\n"+database+"\n")
	r.expect(r.broken("--message", message), "secrets/database-url-password vendor.md:2")
	reset()

	// What is only on the disk is not in the commit.
	r.write("b.js", "clean\n")
	os.WriteFile("b.js", []byte(token), 0o600)
	r.expect(r.broken())
	r.write("b.js", token+"\n")
	os.WriteFile("b.js", []byte("clean"), 0o600)
	r.expect(r.broken(), "secrets/github-pat b.js:1")
}

func TestVerifyInitialRangeIncludesRootCommit(t *testing.T) {
	r := newRepo(t, `[[verify.forbid]]
name = "original"
files = ["argos.toml"]
pattern = "^version=1$"
message = "Use the new format."`)
	r.write("notes", "clean\n")
	r.git("commit", "-qm", "new tip")
	r.expect(r.broken("--range", "HEAD^..HEAD"))
	for _, size := range []int{40, 64} {
		zero := strings.Repeat("0", size)
		r.expect(r.broken("--range", zero+"..HEAD"), "forbid/original argos.toml:1")
		if _, err := output(t, "verify", "--range", zero+"..--all"); err == nil || errors.As(err, new(Status)) {
			t.Errorf("accepted an option in place of a tip: %v", err)
		}
	}
}

func TestVerifyEveryCommitOfAPush(t *testing.T) {
	r := newRepo(t, "")
	base := r.git("rev-parse", "HEAD")
	r.write("a.js", token+"\n")
	r.git("commit", "-qm", "leak")
	r.write("a.js", "clean\n")
	r.git("commit", "-qm", "hidden")
	tip := r.git("rev-parse", "HEAD")
	r.expect(r.broken("--range", base+"..HEAD"), "secrets/github-pat a.js:1")

	zeros := strings.Repeat("0", 40)
	for name, tc := range map[string]struct {
		refs string
		want []string
	}{
		"new branch":     {"refs/heads/x " + tip + " refs/heads/x " + zeros, []string{"secrets/github-pat a.js:1"}},
		"known remote":   {"refs/heads/x " + tip + " refs/heads/x " + base, []string{"secrets/github-pat a.js:1"}},
		"nothing new":    {"refs/heads/x " + tip + " refs/heads/x " + tip, nil},
		"removed branch": {"(delete) " + zeros + " refs/heads/x " + tip, nil},
		"two references": {"refs/heads/x " + tip + " refs/heads/x " + zeros + "\nrefs/tags/v1 " + tip + " refs/tags/v1 " + zeros, []string{"secrets/github-pat a.js:1"}},
	} {
		t.Run(name, func(t *testing.T) {
			stdin(t, tc.refs+"\n")
			r.expect(r.broken("--push"), tc.want...)
		})
	}

	// A secret written while solving the conflict of a merge.
	r.git("checkout", "-qb", "side", base)
	r.write("a.js", "side\n")
	r.git("commit", "-qm", "side")
	r.git("checkout", "-q", "main")
	exec.Command("git", "merge", "side").Run()
	r.write("a.js", "both\n"+token+"\n")
	r.git("commit", "-qm", "merge")
	r.expect(r.broken("--range", tip+"..HEAD"), "secrets/github-pat a.js:2")

	for _, bad := range []string{"gone..HEAD", "HEAD", "..HEAD", "--all..HEAD"} {
		if _, err := output(t, "verify", "--range", bad); err == nil || errors.As(err, new(Status)) {
			t.Errorf("range %q: %v", bad, err)
		}
	}
}

func stdin(t *testing.T, text string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "stdin")
	os.WriteFile(file, []byte(text), 0o600)
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	before := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = before; f.Close() })
}

func TestVerifyProjectRules(t *testing.T) {
	r := newRepo(t, `
[[verify.forbid]]
name = "auth-uid"
files = ["*.sql"]
except = ["old/**"]
pattern = 'auth\.uid\s*\('
message = "Use user_id."
[[verify.together]]
name = "tokens"
when = ["themes/**/*.ts"]
require = ["theme.css"]
message = "Run: npm run tokens"
`)
	base := r.git("rev-parse", "HEAD")
	r.write("a.ts", "auth.uid()\n")
	r.write("old/a.sql", "auth.uid()\n")
	r.write("b.sql", "ok\nselect auth.uid ()\n")
	r.expect(r.broken(), "forbid/auth-uid b.sql:2")
	r.git("commit", "-qm", "past")
	r.write("b.sql", "ok\nselect auth.uid ()\nmore\n")
	r.expect(r.broken()) // The old line is not new.
	r.git("commit", "-qm", "past")

	past := r.git("rev-parse", "HEAD")
	r.write("themes/dark/a.ts", "1\n")
	r.expect(r.broken(), "together/tokens themes/dark/a.ts")
	r.expect(r.broken("forbid"))
	for message, want := range map[string][]string{
		"feat: x\n\nArgos-Allow: together/tokens - only a comment changed\n":                                                       nil,
		"feat: x\n\nArgos-Allow: together/tokens - n/a\n":                                                                          {"together/tokens themes/dark/a.ts"},
		"feat: x\n\nArgos-Allow: forbid/auth-uid - only a comment changed\n":                                                       {"together/tokens themes/dark/a.ts"},
		"feat: x\n# ------------------------ >8 ------------------------\nArgos-Allow: together/tokens - only a comment changed\n": {"together/tokens themes/dark/a.ts"},
	} {
		file := filepath.Join(t.TempDir(), "message")
		os.WriteFile(file, []byte(message), 0o600)
		r.expect(r.broken("--message", file), want...)
	}
	r.git("commit", "-qm", "theme")
	r.expect(r.broken("--range", past+"..HEAD"), "together/tokens themes/dark/a.ts")
	r.write("theme.css", "1\n")
	r.git("commit", "-qm", "css")
	r.expect(r.broken("--range", past+"..HEAD")) // Fixed within the same push.
	r.expect(r.broken("--range", base+"..HEAD"), "forbid/auth-uid b.sql:2")
}

func TestVerifyFrozen(t *testing.T) {
	r := newRepo(t, `
[[verify.frozen]]
name = "migrations"
files = ["drizzle/**/migration.sql"]
message = "Create another one."
`)
	base := r.git("rev-parse", "HEAD")
	r.write("drizzle/1/migration.sql", "create table a ();\n")
	r.write("drizzle/1/snapshot.json", "1\n")
	r.expect(r.broken())
	r.git("commit", "-qm", "first")

	r.write("drizzle/1/snapshot.json", "2\n")
	r.write("drizzle/2/migration.sql", "create table b ();\n")
	r.expect(r.broken())
	r.git("commit", "-qm", "second")

	r.write("drizzle/1/migration.sql", "create table c ();\n")
	r.expect(r.broken(), "frozen/migrations drizzle/1/migration.sql")
	message := filepath.Join(t.TempDir(), "message")
	os.WriteFile(message, []byte("fix: x\n\nArgos-Allow: frozen/migrations - not applied anywhere yet\n"), 0o600)
	r.expect(r.broken("--message", message))
	r.git("commit", "-qF", message)
	r.expect(r.broken("--range", base+"..HEAD"))

	r.git("mv", "drizzle/1", "drizzle/3")
	r.expect(r.broken(), "frozen/migrations drizzle/1/migration.sql")
	r.git("reset", "-q", "--hard")
	r.git("rm", "-q", "-r", "drizzle/2")
	r.expect(r.broken(), "frozen/migrations drizzle/2/migration.sql")
	r.git("commit", "-qm", "remove")
	r.expect(r.broken("--range", base+"..HEAD"), "frozen/migrations drizzle/2/migration.sql")
}

func TestVerifyCommands(t *testing.T) {
	r := newRepo(t, `
[[verify.command]]
name = "always"
run = "test -f argos.toml && test ! -f broken"
[[verify.command]]
name = "only-push"
run = "exit 7"
on = ["push"]
[[verify.command]]
name = "only-sql"
run = "exit 8"
files = ["*.sql"]
[[verify.command]]
name = "hangs"
run = "sleep 30 & sleep 30"
timeout = "300ms"
files = ["slow"]
[[verify.target]]
name = "local"
env = "TARGET_DB"
`)
	os.Mkdir("deep", 0o755)
	t.Chdir("deep") // Commands run at the root.
	r.expect(r.broken())
	r.git("commit", "-q", "--allow-empty", "-m", "x")
	t.Chdir("..")
	r.write("a.sql", "x\n")
	r.expect(r.broken(), "command/only-sql ")
	r.git("reset", "-q", "--hard")
	r.write("broken", "x\n")
	r.expect(r.broken(), "command/always ")
	r.git("reset", "-q", "--hard")
	r.write("slow", "x\n")
	started := time.Now()
	r.expect(r.broken(), "command/hangs ")
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Errorf("the children of the command were left running: %s", elapsed)
	}
	t.Setenv("TARGET_DB", database)
	r.expect(r.broken("target"), "target/local ")
	t.Setenv("TARGET_DB", "postgres://localhost/db")
	r.expect(r.broken("target/local"))
}

func TestVerifyNeedsRulesOfThisRepository(t *testing.T) {
	r := newRepo(t, "")
	other, _ := filepath.Abs("argos.toml")
	outside := t.TempDir()
	r.git("init", "-q", outside)
	t.Chdir(outside)
	if _, err := output(t, "verify", "--config", other); err == nil || !strings.Contains(err.Error(), "not in this repository") {
		t.Errorf("rules of another project: %v", err)
	}
}
