package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/skills"
)

func guided(t *testing.T, answers string, args ...string) string {
	t.Helper()
	stdin(t, answers)
	out, err := output(t, args...)
	if err != nil {
		t.Fatalf("%v: %s: %v", args, out, err)
	}
	return out
}

func setupFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func noSetupFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("unexpected change to %s: %v", path, err)
	}
}

func TestSetupDeclineAndInterruptedInput(t *testing.T) {
	setHome(t, t.TempDir())
	const original = "version=1\n[verify] # keep me\n[[http]]\nurl='https://example.invalid/private-value'\n"
	project(t, original)
	for _, answer := range []string{"q\n", "y\nask\nsource\nn\n", "y\nask\nsource\n\n", "y\nask\nsource\nq\n", "y\nask\nsource\n"} {
		stdin(t, answer)
		out, err := output(t, "setup", "skills")
		if answer == "y\nask\nsource\n" && err == nil {
			t.Fatal("EOF counted as confirmation")
		}
		if strings.Contains(out, "private-value") || string(setupFile(t, config.FileName)) != original {
			t.Fatalf("disclosed or changed configuration: %q", out)
		}
		noSetupFile(t, ".agents")
	}
	t.Chdir(t.TempDir())
	guided(t, "n\nn\ny\nn\nn\nn\nn\nn\nn\n", "init", "--setup")
	noSetupFile(t, config.FileName)
}

func TestSetupSkillScopesAndExistingConfiguration(t *testing.T) {
	const original = "# my configuration\nversion=1\n[verify]\nlinks=true # keep me\n"
	project(t, original)
	doctorFile(t, "go.mod", "module example\n", 0o600)
	doctorFile(t, "src/feature.go", "package feature", 0o600)
	t.Chdir("src")
	out := guided(t, "yes\nask\nsource\ny\n", "setup", "skills")
	if !strings.Contains(out, "Go") || !strings.Contains(out, "*.go") || !strings.Contains(out, "Proposed changes") {
		t.Fatalf("missing source preview: %s", out)
	}
	if _, err := output(t, "skill", "check"); err != nil {
		t.Fatal(err)
	}
	file := "../argos.toml"
	if !strings.Contains(string(setupFile(t, file)), "links=true # keep me") {
		t.Fatal("removed user comments")
	}
	assertRule := func(mode, matches, excludes string) {
		t.Helper()
		c, err := config.Load(file)
		if err != nil || c.Guard == nil || c.Guard.Skills == nil {
			t.Fatalf("missing skills: %v", err)
		}
		s := c.Guard.Skills
		if !s.Enabled || s.OnMissing != mode || len(s.Require) != 1 || !s.Require[0].FileSet.Match(matches) || excludes != "" && s.Require[0].FileSet.Match(excludes) {
			t.Fatalf("wrong scope: %+v", s)
		}
	}
	assertRule("ask", "internal/pkg/feature.go", "src/data.txt")
	guided(t, "y\n2\n2\ny\ny\n", "setup", "skills")
	assertRule("deny", "src/data.txt", "")
	guided(t, "y\n\ncustom\n/invalid\nsrc/**, docs/*.md\ny\ny\n", "setup", "skills")
	assertRule("deny", "docs/guide.md", "internal/lib.go")
	before := setupFile(t, file)
	guided(t, "\n\n\n\n", "setup", "skills")
	if !bytes.Equal(before, setupFile(t, file)) {
		t.Fatal("defaults changed the user's choices")
	}
	if _, err := output(t, "skill", "check"); err != nil {
		t.Fatal(err)
	}
}

func TestSetupContextOptionalChecksAndFreshness(t *testing.T) {
	t.Chdir(t.TempDir())
	setHome(t, t.TempDir())
	doctorFile(t, "go.mod", "module example\n", 0o600)
	doctorFile(t, "README.md", "first", 0o600)
	const choices = "context\nn\ny\nsource\ny\ny\ndeny\ny\n"
	out := guided(t, choices+"n\n", "setup", "skills")
	if !strings.Contains(out, "guard.skills.check_context = true") || !strings.Contains(out, "skill/documentation") {
		t.Fatal(out)
	}
	noSetupFile(t, config.FileName)
	noSetupFile(t, ".agents")
	guided(t, choices+"y\n", "setup", "skills")
	c, err := config.Load(config.FileName)
	if err != nil || c.Guard == nil || c.Guard.Skills == nil {
		t.Fatalf("missing settings: %v", err)
	}
	s := c.Guard.Skills
	if !s.CheckContext || !s.Enabled || s.OnMissing != "deny" || len(s.Require) != 2 ||
		!s.Require[0].FileSet.Match("src/feature.go") || !s.Require[1].FileSet.Match("notes/file.mdx") ||
		strings.Join(s.Require[1].Skills, " ") != "argos argos-reconcile" || c.Verify.Structure {
		t.Fatalf("unexpected rules: %+v", s)
	}
	if !strings.Contains(docsRun(t, "validate"), "guard.skills.check_context") {
		t.Fatal("validate omitted context enforcement")
	}
	docsRun(t, "skill", "check")
	if out := docsRun(t, "doctor"); !strings.Contains(out, "ok Project context: current") {
		t.Fatal(out)
	}
	doctorFile(t, "README.md", "second", 0o600)
	if out, err := output(t, "doctor"); err == nil || !strings.Contains(out, "error Project context: outdated") {
		t.Fatalf("doctor did not identify stale required context: %v %s", err, out)
	}
	guided(t, "3\nn\nn\n\ny\ny\n", "setup", "skills")
	docsRun(t, "skill", "check")
	cfg := string(setupFile(t, config.FileName))
	if strings.Count(cfg, `name = "documentation"`) != 1 {
		t.Fatalf("duplicated documentation rule: %s", cfg)
	}
	if err := os.Remove(skills.GeneratedPath); err != nil {
		t.Fatal(err)
	}
	if out := docsRun(t, "docs", "status"); !strings.Contains(out, "Missing: "+skills.GeneratedPath) {
		t.Fatal(out)
	}
}

func TestSetupDocsOnlyScansAfterConsent(t *testing.T) {
	project(t, "version=1\n[verify]\nrequired=[]\n")
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	marker := filepath.Join(bin, "ran")
	t.Setenv("SCAN_MARKER", marker)
	stubTool(t, filepath.Join(bin, "souei"), "echo invoked > \"$SCAN_MARKER\"\nexit 1",
		"echo invoked > \"%SCAN_MARKER%\"\r\nexit /b 1")
	const consent = "y\ny\nn\n"
	guided(t, consent+"n\n", "setup", "docs")
	noSetupFile(t, marker)
	noSetupFile(t, ".agents")
	stdin(t, consent+"y\n")
	if _, err := output(t, "setup", "docs"); err == nil {
		t.Fatal("accepted failed analyzer")
	}
	noSetupFile(t, ".agents")
	if !strings.Contains(string(setupFile(t, marker)), "invoked") {
		t.Fatal("did not run opted-in scanner")
	}
	guided(t, "y\nn\nn\ny\n", "setup", "docs")
	docsRun(t, "skill", "check")
	if strings.Contains(string(setupFile(t, config.FileName)), "guard.skills") {
		t.Fatal("guide generation alone activated enforcement")
	}
}

func TestSetupDocsProjectsNewRulesIntoSameScan(t *testing.T) {
	r := newRepo(t, `links=true # preserved`)
	r.write("README.md", "initial")
	guided(t, "n\ny\ny\nn\ny\ny\nask\ny\ny\n", "setup", "docs")
	docsRun(t, "skill", "check")
	doc := string(setupFile(t, skills.GeneratedPath))
	if !strings.Contains(doc, "skill/documentation") || !strings.Contains(doc, "Required files: `README.md`") {
		t.Fatal(doc)
	}
	if !strings.Contains(string(setupFile(t, config.FileName)), "# preserved") {
		t.Fatal("lost configuration comments")
	}
}

func TestSetupAgentsAndSoueiAreIndependent(t *testing.T) {
	setHome(t, t.TempDir())
	newRepo(t, "# original")
	before := setupFile(t, config.FileName)
	const settings = `{"permissions":{"allow":["Read"]},"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"other"}]}]}}`
	doctorFile(t, ".claude/settings.json", settings, 0o600)
	guided(t, agentAnswers("yynnn")+"n\n", "setup", "agents")
	noSetupFile(t, ".omp")
	if string(setupFile(t, ".claude/settings.json")) != settings {
		t.Fatal("declining altered Claude settings")
	}
	guided(t, agentAnswers("yynnn")+"y\n", "setup", "agents")
	var got struct {
		Permissions struct{ Allow []string }
		Hooks       map[string][]json.RawMessage
	}
	updated := setupFile(t, ".claude/settings.json")
	if json.Unmarshal(updated, &got) != nil || len(got.Permissions.Allow) != 1 || got.Permissions.Allow[0] != "Read" ||
		len(got.Hooks["PreToolUse"]) != 2 || !bytes.Contains(got.Hooks["PreToolUse"][0], []byte("other")) || len(got.Hooks["PostToolUse"]) != 1 {
		t.Fatalf("unexpected merge: %s", updated)
	}
	if !doctorHook("omp", ".omp/extensions/argos.ts") || !bytes.Equal(before, setupFile(t, config.FileName)) {
		t.Fatal("agent setup missing or changed the configuration")
	}
	guided(t, "n\nn\nn\n", "setup", "agents")
	noSetupFile(t, ".pi")
	if !bytes.Equal(updated, setupFile(t, ".claude/settings.json")) {
		t.Fatal("second setup duplicated hooks")
	}
	for _, on := range []bool{true, false} {
		answer := "y"
		if !on {
			answer = "n"
		}
		guided(t, answer+"\ny\n", "setup", "souei")
		c, err := config.Load(config.FileName)
		if err != nil || c.Verify.Structure != on {
			t.Fatalf("structure should be %v: %v", on, err)
		}
	}
	noSetupFile(t, ".agents")
}

func TestSetupConflictLeavesOtherChoicesUntouched(t *testing.T) {
	setHome(t, t.TempDir())
	newRepo(t, "")
	before := setupFile(t, config.FileName)
	doctorFile(t, ".omp/extensions/argos.ts", "my extension", 0o600)
	stdin(t, "y\nask\nall\ny\ny\ny\nn\nn\nn\nn\nn\ny\n")
	if _, err := output(t, "setup"); err == nil || !strings.Contains(err.Error(), "argos.ts") {
		t.Fatalf("ignored a conflicting extension: %v", err)
	}
	if !bytes.Equal(before, setupFile(t, config.FileName)) || string(setupFile(t, ".omp/extensions/argos.ts")) != "my extension" {
		t.Fatal("conflict modified user files")
	}
	noSetupFile(t, ".agents")
	noSetupFile(t, ".claude")
}

func TestSetupIntegrationWarningsPreserveProjectPolicy(t *testing.T) {
	r := newRepo(t, `root = ["argos.toml", ".gitignore", "src/"]`)
	before := setupFile(t, config.FileName)
	home := t.TempDir()
	setHome(t, home)
	out := guided(t, agentAnswers("nynnn")+"n\n", "setup", "agents")
	if !strings.Contains(out, "verify.root excludes .omp/") {
		t.Fatalf("missing warnings before confirmation: %s", out)
	}
	noSetupFile(t, ".omp")
	guided(t, agentAnswers("nynnn")+"y\n", "setup", "agents")
	// An older installation may already have both scopes.
	doctorFile(t, filepath.Join(home, ".omp/agent/extensions/argos.ts"), "// Created by: argos connect omp\npi.on(\"tool_call\", guard);", 0o600)
	guided(t, "n\ny\ny\n", "setup", "skills")
	diagnose := func() string {
		t.Helper()
		out, err := output(t, "doctor")
		if err != nil || !strings.Contains(out, "duplicate prompts") {
			t.Fatalf("missing double connection warning: %v: %s", err, out)
		}
		return out
	}
	if out := diagnose(); !strings.Contains(out, "verify.root excludes .agents/") || !strings.Contains(out, "verify.root excludes .omp/") {
		t.Fatalf("missed policy conflicts: %s", out)
	}
	noSetupFile(t, ".gitignore")
	r.write(".gitignore", "/"+skills.GeneratedPath+"\n/.omp/extensions/argos.ts\n")
	if out := diagnose(); strings.Contains(out, "verify.root excludes") {
		t.Fatalf("warned about ignored integrations: %s", out)
	}
	r.expect(r.broken())
	r.write(".omp/other.ts", "export {}\n")
	r.expect(r.broken(), "root .omp/")
	if !bytes.Equal(before, setupFile(t, config.FileName)) {
		t.Fatal("setup relaxed the root policy")
	}
}

func TestSetupGitPreviewIsAtomic(t *testing.T) {
	setHome(t, t.TempDir())
	newRepo(t, "")
	const commit = ".git/hooks/commit-msg"
	const push = ".git/hooks/pre-push"
	for _, input := range []string{"", "n\n", "q\n"} {
		stdin(t, input)
		out, err := output(t, "setup", "hooks")
		if (err != nil) != (input == "") || !strings.Contains(out, commit) || !strings.Contains(out, push) {
			t.Fatalf("preview %q: %v, %s", input, err, out)
		}
		noSetupFile(t, commit)
		noSetupFile(t, push)
	}
	stdin(t, strings.Repeat("n\n", 8)+"y\ny\ny\n")
	if _, err := output(t, "setup"); err == nil || !strings.Contains(err.Error(), "devDependency") {
		t.Fatalf("missing CI dependency: %v", err)
	}
	noSetupFile(t, commit)
	noSetupFile(t, push)
	noSetupFile(t, ".github")
	guided(t, "y\n", "setup", "hooks")
	out, err := output(t, "doctor")
	if err != nil || !strings.Contains(out, commit+": installed") || !strings.Contains(out, push+": installed") {
		t.Fatalf("installed hooks: %v, %s", err, out)
	}
}

func TestSetupKeepsExistingGitHooks(t *testing.T) {
	setHome(t, t.TempDir())
	newRepo(t, "")
	const commit, mine = ".git/hooks/commit-msg", "#!/bin/sh\necho mine\n"
	doctorFile(t, commit, mine, 0o700)
	stdin(t, strings.Repeat("n\n", 12))
	out, err := output(t, "setup")
	if err != nil || !strings.Contains(out, "Kept as it is: "+commit) || strings.Contains(out, "Install commit-msg and pre-push hooks?") {
		t.Fatalf("an existing hook must not stop the setup: %v, %s", err, out)
	}
	if string(setupFile(t, commit)) != mine {
		t.Fatal("changed the hook of the project")
	}
}

func TestInitGuardSkillsWithoutPrompts(t *testing.T) {
	t.Chdir(t.TempDir())
	stdin(t, "")
	for _, args := range [][]string{{"init", "--guard-skills"}, {"init", "--user", "--guard-skills", "--skill"}, {"init", "--setup", "--skill"}, {"setup", "unknown"}} {
		if _, err := output(t, args...); err == nil {
			t.Fatalf("invalid arguments accepted: %v", args)
		}
		noSetupFile(t, config.FileName)
	}
	doctorFile(t, "tsconfig.json", "{}", 0o600)
	if _, err := output(t, "init", "--skill", "--guard-skills", "--souei"); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(config.FileName)
	if err != nil || !c.Verify.Structure || c.Guard.Skills.OnMissing != "ask" || !c.Guard.Skills.Require[0].FileSet.Match("src/page.tsx") {
		t.Fatalf("wrong defaults: %+v, %v", c, err)
	}
	if _, err := output(t, "skill", "check"); err != nil {
		t.Fatal(err)
	}
	noSetupFile(t, ".claude")
	noSetupFile(t, ".omp")
	noSetupFile(t, "node_modules")
	if _, err := os.Stat(filepath.FromSlash(skills.GeneratedPath)); err != nil {
		t.Fatal(err)
	}
}
