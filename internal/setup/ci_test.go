package setup_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/altvoratech/argos/internal/setup"
)

const ciManifest = `{"devDependencies":{"@altvoratech/argos":"^1.0.0","@altvoratech/souei":"1.0.0"}}`
const ciLock = `{"lockfileVersion":3,"packages":{
  "":` + ciManifest + `,
  "node_modules/@altvoratech/argos":{"version":"1.1.0","integrity":"sha512-abc"},
  "node_modules/@altvoratech/souei":{"version":"1.0.0","integrity":"sha512-def"}
}}`

func ciFile(t *testing.T, root, name, data string) {
	t.Helper()
	file := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCIRequiresLockedProjectTools(t *testing.T) {
	for _, tc := range []struct {
		name, manifest, lock string
		souei                bool
	}{
		{"no project dependency", "", "", false},
		{"production dependency", strings.Replace(ciManifest, "devDependencies", "dependencies", 1), ciLock, false},
		{"local tarball", strings.Replace(ciManifest, "^1.0.0", "file:argos.tgz", 1), strings.Replace(ciLock, "^1.0.0", "file:argos.tgz", 1), false},
		{"no lockfile", ciManifest, "", false},
		{"invalid lock", ciManifest, `{}`, false},
		{"stale root", ciManifest, strings.Replace(ciLock, "^1.0.0", "^2.0.0", 1), false},
		{"unresolved", ciManifest, strings.Replace(ciLock, "1.1.0", "latest", 1), false},
		{"linked", ciManifest, strings.Replace(ciLock, `"version"`, `"link":true,"version"`, 1), false},
		{"missing integrity", ciManifest, strings.Replace(ciLock, "sha512-abc", "", 1), false},
		{"missing Souei", ciManifest, strings.Replace(ciLock, "node_modules/@altvoratech/souei", "other", 1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.manifest != "" {
				ciFile(t, root, "package.json", tc.manifest)
			}
			if tc.lock != "" {
				ciFile(t, root, "package-lock.json", tc.lock)
			}
			if changed, err := setup.PlanCI(setup.New(root), root, tc.souei); err == nil || changed {
				t.Fatalf("accepted unusable dependencies: %v, %v", changed, err)
			}
		})
	}
}

func TestCIPreservesCustomWorkflowAndRechecksLock(t *testing.T) {
	root := t.TempDir()
	ciFile(t, root, "package.json", ciManifest)
	ciFile(t, root, "package-lock.json", ciLock)
	p := setup.New(root)
	if _, err := setup.PlanCI(p, root, true); err != nil {
		t.Fatal(err)
	}
	ciFile(t, root, "npm-shrinkwrap.json", `{}`)
	if p.Apply() == nil {
		t.Fatal("applied a preview after npm's effective lockfile changed")
	}
	if _, err := setup.PlanCI(setup.New(root), root, true); err == nil {
		t.Fatal("ignored npm-shrinkwrap.json")
	}
	ciFile(t, root, "npm-shrinkwrap.json", ciLock)
	ciFile(t, root, setup.CIPath, "name: custom\n")
	p = setup.New(root)
	if _, err := setup.PlanCI(p, root, true); err == nil {
		t.Fatal("would replace a custom workflow")
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(root, setup.CIPath)); err != nil || string(b) != "name: custom\n" {
		t.Fatalf("custom workflow changed: %q, %v", b, err)
	}
}

func TestCIWorkflowChecksEveryCommit(t *testing.T) {
	root := t.TempDir()
	ciFile(t, root, "package.json", strings.ReplaceAll(ciManifest, "@altvoratech/souei", "other"))
	ciFile(t, root, "package-lock.json", strings.ReplaceAll(ciLock, "@altvoratech/souei", "other"))
	p := setup.New(root)
	if changed, err := setup.PlanCI(p, root, false); err != nil || !changed {
		t.Fatalf("plan: %v, %v", changed, err)
	}
	file := filepath.Join(root, setup.CIPath)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("wrote a workflow before confirmation")
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if changed, err := setup.PlanCI(setup.New(root), root, false); changed || err != nil {
		t.Fatalf("second plan: %v, %v", changed, err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct{ Steps []struct{ Run string } }
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	steps := workflow.Jobs["verify"].Steps
	if len(steps) == 0 {
		t.Fatal("no verification steps")
	}
	script := steps[len(steps)-1].Run
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, "node_modules/@altvoratech/argos/bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// Windows needs a privilege to link, so it runs a copy of the test binary.
	if runtime.GOOS == "windows" {
		program, err := os.ReadFile(binary)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bin, "argos.js"), program, 0o755); err != nil {
			t.Fatal(err)
		}
	} else if err := os.Symlink(binary, filepath.Join(bin, "argos.js")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=CI", "-c", "user.email=test@example.invalid"}, args...)...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	zero := strings.Repeat("0", 40)
	secret := "ghp_" + "ab1defGh7jklMn2pqrStuv8xyzO1234567z9"
	check := func(event, branch, base, want string) {
		t.Helper()
		shell := "bash"
		if runtime.GOOS == "windows" {
			// The bash on PATH may be the launcher of WSL, not the one of Git.
			out, err := exec.Command("git", "--exec-path").Output()
			if err != nil {
				t.Fatal(err)
			}
			shell = filepath.Join(strings.TrimSpace(string(out)), "..", "..", "..", "bin", "bash.exe")
		}
		cmd := exec.Command(shell, "-e", "-c", script)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GITHUB_EVENT_NAME="+event, "GITHUB_REF=refs/heads/"+branch,
			"DEFAULT_BRANCH=trunk", "BASE="+base, fmt.Sprintf("CREATED=%t", base == zero), "GORACE=atexit_sleep_ms=0")
		out, err := cmd.CombinedOutput()
		if (err == nil) != (want == "verified") || !strings.Contains(string(out), want) || strings.Contains(string(out), secret) {
			t.Fatalf("%s on %s from %q: want %q, got %v: %s", event, branch, base, want, err, out)
		}
	}
	git("init", "-q", "-b", "trunk")
	ciFile(t, root, "argos.toml", "version=1\n[verify]\nrequired=['argos.toml']\n")
	git("add", "argos.toml")
	git("commit", "-qm", "initial")
	start := git("rev-parse", "HEAD")
	check("push", "trunk", zero, "verified")
	git("update-ref", "refs/remotes/origin/trunk", start)
	ciFile(t, root, "code", secret+"\n")
	git("add", "code")
	git("commit", "-qm", "add")
	ciFile(t, root, "code", "clean\n")
	git("commit", "-qam", "remove")
	for _, event := range []string{"push", "pull_request"} {
		check(event, "topic", start, "secrets/github-pat")
	}
	check("push", "topic", zero, "secrets/github-pat")
	check("push", "trunk", zero, "secrets/github-pat")
	// A new branch pointing at the default tip has no new commits.
	git("update-ref", "refs/remotes/origin/trunk", "HEAD")
	check("push", "topic", zero, "verified")
	check("push", "topic", strings.Repeat("f", 40), "")
	check("pull_request", "topic", "", "")
	clean := git("rev-parse", "HEAD")
	git("commit", "--allow-empty", "-qm", "later push")
	check("push", "trunk", clean, "verified")
}
