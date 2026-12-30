package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/setup"
)

func TestProjectRulesDetectsConventionsWithoutLeaking(t *testing.T) {
	r := newRepo(t, `
[[verify.command]]
name = "tests"
run = "pnpm test"
`)
	isolatedHome(t)
	r.write("README.md", "# App\n")
	r.write("README.pt-BR.md", "# App\n")
	r.write("CHANGELOG.md", "# Changes\n")
	r.write("go.mod", "module example.com/app\n")
	r.write("cmd/main.go", "package main\n")
	r.write("pnpm-lock.yaml", "lockfileVersion: '9.0'\n")
	r.write("package.json", `{"scripts":{"test":"echo private-test-secret","lint":"eslint --token=private-lint-secret","typecheck":"tsc --noEmit"}}`)
	r.write("messages/en.json", `{"hello":"hi"}`)
	r.write("messages/pt-BR.json", `{"hello":"oi"}`)
	r.write("mixed/en.json", `{"a":"1"}`)
	r.write("mixed/config.json", `{"b":"2"}`)
	r.write(token+"/en.json", `{"a":"1"}`)
	r.write(token+"/pt.json", `{"a":"1"}`)
	r.write(".agents/skills/argos/SKILL.md", "---\nname: argos\ndescription: Guide\n---\nInstructions.\n")
	r.write(".agents/skills/argos-reconcile/SKILL.md", "---\nname: argos-reconcile\ndescription: Reconcile\n---\nInstructions.\n")
	r.write(".agents/skills/custom-db/SKILL.md", "---\nname: custom-db\ndescription: DB\n---\nInstructions.\n")
	// Untracked files must not influence rule suggestions.
	doctorFile(t, "untracked/en.json", `{"a":"1"}`, 0o600)
	doctorFile(t, "untracked/fr.json", `{"a":"1"}`, 0o600)

	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	stubTool(t, filepath.Join(bin, "souei"), "exit 0", "exit /b 0")

	before := setupFile(t, config.FileName)
	raw := docsRun(t, "project", "rules", "--json")
	if !bytes.Equal(before, setupFile(t, config.FileName)) {
		t.Fatal("read-only rules command modified argos.toml")
	}
	for _, secret := range []string{"private-test-secret", "private-lint-secret", token, "untracked/", "untracked/*.json"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("leaked %q in rules output: %s", secret, raw)
		}
	}
	if !strings.Contains(raw, "Skipped 2 untracked files.") {
		t.Fatalf("missing skipped untracked note: %s", raw)
	}
	var report rulesReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatalf("invalid JSON: %v: %s", err, raw)
	}
	ids := map[string]bool{}
	for _, s := range report.Suggestions {
		ids[s.ID] = true
	}
	for _, want := range []string{
		"verify.root",
		"verify.required",
		"verify.links",
		"verify.structure",
		"verify.together/readme-pt-br",
		"verify.together/changelog",
		"verify.same_keys/messages",
		"verify.command/go-vet",
		"verify.command/go-test",
		"verify.command/lint",
		"verify.command/typecheck",
		"guard.skills.require/argos",
		"guard.skills.require/documentation",
	} {
		if !ids[want] {
			t.Errorf("missing suggestion %q in %v", want, ids)
		}
	}
	for _, unwanted := range []string{"verify.same_keys/mixed", "verify.command/test"} {
		if ids[unwanted] {
			t.Errorf("unexpected suggestion %q", unwanted)
		}
	}
	if len(report.UnconfiguredSkills) != 1 || report.UnconfiguredSkills[0] != "custom-db" {
		t.Fatalf("unconfigured skills = %v", report.UnconfiguredSkills)
	}
	proposal := docsRun(t, "project", "rules", "--toml")
	parsed, err := config.Parse(config.FileName, []byte(proposal))
	if err != nil || parsed.Verify == nil || !parsed.Verify.Links || !parsed.Verify.Structure ||
		len(parsed.Verify.SameKeys) != 1 || len(parsed.Verify.Required) == 0 || len(parsed.Verify.Root) == 0 ||
		!strings.Contains(proposal, "pnpm run lint") || strings.Contains(proposal, "private-lint-secret") {
		t.Fatalf("invalid or incomplete TOML proposal: %v: %s", err, proposal)
	}
	if !bytes.Equal(before, setupFile(t, config.FileName)) {
		t.Fatal("rules --toml wrote argos.toml")
	}
	if out := docsRun(t, "project", "rules"); !strings.Contains(out, "custom-db") || !strings.Contains(out, "argos project rules --apply") || strings.Contains(out, "Skipped: Skipped ") || !strings.Contains(out, "Skipped 2 untracked files.") {
		t.Fatalf("unexpected human output: %s", out)
	}
}

func TestBulkSelectionExcludesCommandsAnalyzerAndSkills(t *testing.T) {
	r := newRepo(t, `
[guard.skills]
enabled = false
on_missing = "deny"
[[guard.skills.require]]
name = "legacy"
files = ["db/**"]
skills = ["old"]
`)
	isolatedHome(t)
	r.write("go.mod", "module demo\n")
	r.write("README.md", "# Demo")
	r.write(".agents/skills/argos/SKILL.md", "---\nname: argos\ndescription: Guide\n---\nGuide")
	bin := t.TempDir()
	stubTool(t, filepath.Join(bin, "souei"), "exit 0", "exit /b 0")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	base := setupFile(t, config.FileName)
	c, err := config.Parse(filepath.Join(root, config.FileName), base)
	if err != nil {
		t.Fatal(err)
	}
	report, err := collectRules(t.Context(), root, c, base, true)
	if err != nil {
		t.Fatal(err)
	}
	rules := report.Suggestions
	p := &prompts{input: bufio.NewScanner(strings.NewReader("all\ny\n"))}
	selected, err := chooseRules(p, rules, 1, "skip")
	if err != nil || selected[0] {
		t.Fatalf("bulk selection included an existing review item: %v %v", selected, err)
	}
	opts, _, err := selectedRules(p, c, rules, 1, selected)
	if err != nil || opts.Links == nil || len(opts.Root) == 0 || opts.Structure != nil || len(opts.Commands)+len(opts.SkillRequires) != 0 {
		t.Fatalf("unsafe bulk selection: %+v %v", opts, err)
	}
	individual := make(map[int]bool)
	for i, r := range rules {
		if r.group() != staticRule {
			individual[i] = true
		}
	}
	opts, preview, err := selectedRules(p, c, rules, 0, individual)
	text := strings.Join(preview, "\n")
	if err != nil || opts.Structure == nil || len(opts.Commands) != 2 || opts.Enabled == nil || !*opts.Enabled ||
		!strings.Contains(text, "legacy") || !strings.Contains(text, "db/**") || !strings.Contains(text, "on_missing = deny") {
		t.Fatalf("incomplete explicit preview: %s %v", text, err)
	}
}

func TestNewProjectStatusAndWizardSuggestions(t *testing.T) {
	r := newRepo(t, "")
	isolatedHome(t)
	r.git("rm", "-q", config.FileName)
	r.write("README.md", "# App")
	r.write("package.json", `{"scripts":{"lint":"never-run"}}`)
	status := docsRun(t, "project")
	for _, want := range []string{"No project rules", "Git hook:", "GitHub Actions:", "Rule suggestions:", "Souei (optional)"} {
		if !strings.Contains(status, want) {
			t.Fatalf("missing %s: %s", want, status)
		}
	}
	out := guided(t, "all\nq\n", "project", "setup")
	if !strings.Contains(out, "verify.required") || !strings.Contains(out, "verify.command/lint") || strings.Contains(out, "never-run") {
		t.Fatalf("unexpected guided suggestions: %s", out)
	}
	noSetupFile(t, config.FileName)
}

func TestSuggestedRulesProtectEditedContext(t *testing.T) {
	r := newRepo(t, "")
	isolatedHome(t)
	r.write("README.md", "# Demo")
	docsRun(t, "skill", "update", "--scan")
	const manual = ".agents/skills/argos/references/project-map.md"
	docsWrite(t, manual, "manual changes")
	before := setupFile(t, config.FileName)
	for _, args := range [][]string{{"project", "rules", "--apply"}, {"project", "update"}} {
		stdin(t, "all\n")
		if _, err := output(t, args...); err == nil || !strings.Contains(err.Error(), "manual or has been edited") {
			t.Fatalf("%v failed to protect manual changes: %v", args, err)
		}
		if !bytes.Equal(before, setupFile(t, config.FileName)) || string(setupFile(t, manual)) != "manual changes" {
			t.Fatal("partial rule application after context failure")
		}
	}
}

func TestProjectRulesRespectsExplicitOptOutsAndPlaceholderTest(t *testing.T) {
	r := newRepo(t, "links = false\nstructure = false\n")
	r.write("README.md", "# App\n")
	r.write("package.json", `{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"}}`)
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	stubTool(t, filepath.Join(bin, "souei"), "exit 0", "exit /b 0")

	raw := docsRun(t, "project", "rules", "--json")
	var report rulesReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	for _, s := range report.Suggestions {
		if s.ID == "verify.links" || s.ID == "verify.structure" || s.ID == "verify.command/test" {
			t.Fatalf("ignored explicit opt-out or npm placeholder: %s", s.ID)
		}
	}
}

func TestProjectRulesApplyRequiresHumanAndRestoresNewConfig(t *testing.T) {
	t.Chdir(t.TempDir())
	home := isolatedHome(t)
	doctorFile(t, "go.mod", "module example\n", 0o600)
	doctorFile(t, "README.md", "# App\n", 0o600)

	// Invalid combinations rejected.
	for _, args := range [][]string{
		{"project", "rules", "--json", "--toml"},
		{"project", "rules", "--apply", "--json"},
		{"user", "rules"},
		{"project", "rules", "--config", "other.toml"},
	} {
		if _, err := output(t, args...); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}

	// Running inside an agent must refuse to write even with "apply".
	t.Setenv("AGENT", "test")
	stdin(t, "1\napply\n")
	if _, err := output(t, "project", "rules", "--apply"); err == nil || !strings.Contains(err.Error(), "only a person") {
		t.Fatalf("agent applied generated rules: %v", err)
	}
	noSetupFile(t, config.FileName)
	noSetupFile(t, filepath.Join(home, "config/argos/backups"))

	// Exercise the apply + review backup + restore flow on a missing argos.toml.
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	base := []byte(projectTemplate)
	c, err := config.Parse(filepath.Join(root, config.FileName), base)
	if err != nil {
		t.Fatal(err)
	}
	report, err := collectRules(t.Context(), root, c, nil, false)
	if err != nil || len(report.Suggestions) == 0 {
		t.Fatalf("expected suggestions: %+v %v", report, err)
	}
	var opts config.SetupOptions
	for _, s := range report.Suggestions {
		if s.ID == "verify.command/go-vet" {
			s.apply(&opts)
		}
	}
	data, err := config.Configure(base, opts)
	if err != nil {
		t.Fatal(err)
	}
	plan := setup.New(root)
	if _, err := plan.ReadLimit(config.FileName, 2<<20); err != nil {
		t.Fatal(err)
	}
	if err := plan.Put(config.FileName, data); err != nil {
		t.Fatal(err)
	}
	store, file, err := reviewStorage(root, "rulescreate")
	if err != nil {
		t.Fatal(err)
	}
	if err := plan.PlanReviewBackup(store, file); err != nil {
		t.Fatal(err)
	}
	if err := store.Apply(); err != nil {
		t.Fatal(err)
	}
	if err := plan.Apply(); err != nil {
		t.Fatal(err)
	}
	loaded, err := config.Load(config.FileName)
	if err != nil || len(loaded.Verify.Command) != 1 || loaded.Verify.Command[0].Name != "go-vet" {
		t.Fatalf("unexpected created config: %+v %v", loaded, err)
	}
	restore := setup.New(root)
	store, file, err = reviewStorage(root, "rulescreate")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restore.PlanReviewRestore(store, file); err != nil {
		t.Fatal(err)
	}
	if err := restore.Apply(); err != nil {
		t.Fatal(err)
	}
	noSetupFile(t, config.FileName)
}

func TestProjectDoctorDoesNotFallbackToUserConfig(t *testing.T) {
	t.Chdir(t.TempDir())
	home := isolatedHome(t)
	// A disk path must be absolute, and "/" is not one on Windows.
	disk := "version=1\n[[disk]]\npath='" + filepath.ToSlash(home) + "'\n"
	docsWrite(t, filepath.Join(home, "config/argos/argos.toml"), disk)
	out, err := output(t, "project", "doctor")
	if err == nil || !strings.Contains(out, "no project argos.toml found") || strings.Contains(out, "config/argos/argos.toml") {
		t.Fatalf("project doctor fell back to user monitoring config: %q %v", out, err)
	}
	plainOut, plainErr := output(t, "doctor")
	if plainErr != nil || !strings.Contains(plainOut, "Config (user monitoring fallback)") {
		t.Fatalf("plain doctor did not label monitoring fallback: %q %v", plainOut, plainErr)
	}
	userOut := docsRun(t, "doctor", "--user")
	if !strings.Contains(userOut, "optional monitoring config:") {
		t.Fatalf("doctor --user omitted separate monitoring note: %s", userOut)
	}
}

func TestProjectScopeIncludesLocalCommandsAndEnrichedStatus(t *testing.T) {
	r := newRepo(t, "")
	isolatedHome(t)
	guided(t, agentAnswers("ynnnn")+"y\n", "setup", "agents")
	legacySettings(t, ".claude/settings.json", "project")
	r.write("README.md", "# App\n")
	r.write("package.json", `{"scripts":{"lint":"eslint"}}`)

	out := docsRun(t, "project")
	for _, want := range []string{
		"project: Update available",
		"Refresh outdated project hooks with: argos project update --hooks",
		"Git hook:",
		"argos project setup hooks",
		"GitHub Actions: not configured",
		"Rule suggestions:",
	} {
		if strings.Contains(out, "argos project setup ci") {
			t.Errorf("unexpected setup ci suggestion without devDependencies: %s", out)
		}
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in project status: %s", want, out)
		}
	}
	updOut := guided(t, "q\n", "project", "update")
	if !strings.Contains(updOut, "argos project update --hooks") {
		t.Fatalf("project update omitted outdated hooks note: %s", updOut)
	}

	if ro := docsRun(t, "project", "readonly"); !strings.Contains(ro, "Read-only is off") {
		t.Fatalf("project readonly: %s", ro)
	}
	if al := docsRun(t, "project", "allow"); !strings.Contains(al, "No permission") {
		t.Fatalf("project allow: %s", al)
	}
	for _, args := range [][]string{
		{"help", "project", "rules"},
		{"project", "rules", "--help"},
		{"help", "project", "doctor"},
		{"help", "project", "allow"},
		{"help", "project", "readonly"},
	} {
		if h, err := output(t, args...); err != nil || !strings.Contains(h, "Usage: argos ") {
			t.Fatalf("%v: %q %v", args, h, err)
		}
	}
	for _, args := range [][]string{
		{"user", "allow"},
		{"user", "readonly"},
		{"user", "context"},
		{"user", "requests"},
		{"user", "judge"},
		{"rules"},
		{"help", "rules"},
		{"project", "context"},
		{"project", "requests"},
		{"project", "judge", "--dry-run"},
		{"project", "judge", "--project", "--dry-run"},
		{"help", "project", "judge"},
	} {
		if _, err := output(t, args...); err == nil {
			t.Fatalf("accepted unexpected command %v", args)
		}
	}
	for _, name := range []string{"context", "requests", "judge"} {
		if out := docsRun(t, "help", name); !strings.Contains(out, "Usage: argos "+name) {
			t.Errorf("missing original command help for %s", name)
		}
	}
}

func TestProjectRulesEdgeCases(t *testing.T) {
	origPATH := os.Getenv("PATH")
	// Non-Git project with untracked-free local files and no Souei.
	t.Chdir(t.TempDir())
	setHome(t, t.TempDir())
	t.Setenv("PATH", t.TempDir())
	doctorFile(t, "argos.toml", "version=1\n[guard]\n", 0o600)
	doctorFile(t, "README.md", "# Local\n", 0o600)
	doctorFile(t, "i18n/en.json", `{"k":"v"}`, 0o600)
	doctorFile(t, "i18n/es.json", `{"k":"v"}`, 0o600)

	raw := docsRun(t, "project", "rules", "--json")
	var report rulesReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, s := range report.Suggestions {
		ids[s.ID] = true
	}
	if ids["verify.root"] || ids["verify.structure"] || !ids["verify.links"] || !ids["verify.same_keys/i18n"] {
		t.Fatalf("unexpected non-Git suggestions: %v", ids)
	}

	// Cancel/invalid/EOF on --apply leave argos.toml untouched.
	before := setupFile(t, config.FileName)
	for _, input := range []string{"\n", "q\n", "99\n", "abc\n", ""} {
		stdin(t, input)
		_, err := output(t, "project", "rules", "--apply")
		if (input == "99\n" || input == "abc\n" || input == "") && err == nil {
			t.Errorf("expected error for input %q", input)
		}
		if !bytes.Equal(before, setupFile(t, config.FileName)) {
			t.Fatalf("input %q modified argos.toml", input)
		}
	}

	// Existing same_keys and command rules prevent duplicates; untracked manifests skipped.
	t.Setenv("PATH", origPATH)
	r := newRepo(t, `
[[verify.same_keys]]
name = "translations"
files = ["messages/*.json"]
[[verify.command]]
name = "vet"
run = "go vet ./..."
`)
	r.write("messages/en.json", `{"a":"1"}`)
	r.write("messages/pt.json", `{"a":"1"}`)
	doctorFile(t, "go.mod", "module untracked\n", 0o600)
	doctorFile(t, "package.json", `{"scripts":{"lint":"eslint"}}`, 0o600)
	raw = docsRun(t, "project", "rules", "--json")
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	for _, s := range report.Suggestions {
		if strings.HasPrefix(s.ID, "verify.same_keys/") || strings.HasPrefix(s.ID, "verify.command/") {
			t.Fatalf("suggested duplicate or untracked rule: %s", s.ID)
		}
	}
}

func TestProjectRulesRootLocalesOptOutsAndManifestEdgeCases(t *testing.T) {
	// Homonyms in a nested directory must not participate in the root rule.
	r := newRepo(t, "")
	isolatedHome(t)
	r.write("en.json", `{"k":"v"}`)
	r.write("pt-BR.json", `{"k":"v"}`)
	r.write("sub/config.json", `{"other":true}`)
	r.write("sub/en.json", `{"other":true}`)
	r.write("mixed/en.JSON", `{"k":"v"}`)
	r.write("mixed/es.json", `{"k":"v"}`)
	raw := docsRun(t, "project", "rules", "--json")
	var report rulesReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	proposal := docsRun(t, "project", "rules", "--toml")
	cfg, err := config.Parse(config.FileName, []byte(proposal))
	if err != nil || len(cfg.Verify.SameKeys) != 2 {
		t.Fatalf("expected two valid locale rules: %v: %s", err, proposal)
	}
	for _, r := range cfg.Verify.SameKeys {
		switch r.Name {
		case "locales":
			if !r.FileSet.Match("en.json") || !r.FileSet.Match("pt-BR.json") || r.FileSet.Match("sub/en.json") {
				t.Fatalf("root locales escaped their directory: %v", r.Files)
			}
		case "mixed":
			if !r.FileSet.Match("mixed/en.JSON") || !r.FileSet.Match("mixed/es.json") {
				t.Fatalf("mixed-case locales omitted: %v", r.Files)
			}
		default:
			t.Fatalf("unexpected locale rule %s", r.Name)
		}
	}

	// Explicit empty lists opt out of same_keys, command, and guard.skills.require.
	r = newRepo(t, `
same_keys = []
command = []
[guard.skills]
require = []
`)
	r.write("messages/en.json", `{"a":"1"}`)
	r.write("messages/fr.json", `{"a":"1"}`)
	r.write("go.mod", "module example\n")
	r.write(".agents/skills/argos/SKILL.md", "---\nname: argos\ndescription: Guide\n---\nInstructions.\n")
	r.write(".agents/skills/argos-reconcile/SKILL.md", "---\nname: argos-reconcile\ndescription: Reconcile\n---\nInstructions.\n")
	r.write(".agents/skills/extra/SKILL.md", "---\nname: extra\ndescription: Extra\n---\nInstructions.\n")
	raw = docsRun(t, "project", "rules", "--json")
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	for _, s := range report.Suggestions {
		if strings.HasPrefix(s.ID, "verify.same_keys/") || strings.HasPrefix(s.ID, "verify.command/") || strings.HasPrefix(s.ID, "guard.skills.require/") {
			t.Fatalf("ignored explicit empty opt-out: %s", s.ID)
		}
	}
	if len(report.UnconfiguredSkills) != 1 || report.UnconfiguredSkills[0] != "extra" {
		t.Fatalf("expected extra in unconfigured_skills: %v", report.UnconfiguredSkills)
	}

	// Documentation rule alone must not suppress guard.skills.require/argos for tracked code;
	// untracked manifests must not generate guard.skills.require/argos.
	r = newRepo(t, `
[guard.skills]
enabled = true
[[guard.skills.require]]
name = "documentation"
files = ["**/*.md", "**/*.mdx"]
skills = ["argos", "argos-reconcile"]
on = ["write"]
`)
	r.write(".agents/skills/argos/SKILL.md", "---\nname: argos\ndescription: Guide\n---\nInstructions.\n")
	r.write(".agents/skills/argos-reconcile/SKILL.md", "---\nname: argos-reconcile\ndescription: Reconcile\n---\nInstructions.\n")
	doctorFile(t, "go.mod", "module untracked\n", 0o600)
	raw = docsRun(t, "project", "rules", "--json")
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	for _, s := range report.Suggestions {
		if strings.HasPrefix(s.ID, "guard.skills.require/") {
			t.Fatalf("unexpected skill rule (untracked manifest or duplicate docs): %s", s.ID)
		}
	}
	r.git("add", "go.mod")
	raw = docsRun(t, "project", "rules", "--json")
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, s := range report.Suggestions {
		ids[s.ID] = true
	}
	if !ids["guard.skills.require/argos"] || ids["guard.skills.require/documentation"] {
		t.Fatalf("expected only guard.skills.require/argos, got %v", ids)
	}

	// Bun test and go test -race deduplication, case-insensitive placeholder skip,
	// and symlinked manifest resilience.
	r = newRepo(t, `
[[verify.command]]
name = "unit"
run = "bun test"
[[verify.command]]
name = "race"
run = "go test -race ./..."
`)
	r.write("go.mod", "module example\n")
	r.write("bun.lock", "")
	r.write("package.json", `{"scripts":{"test":"bun test","lint":"eslint"}}`)
	raw = docsRun(t, "project", "rules", "--json")
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	ids = map[string]bool{}
	for _, s := range report.Suggestions {
		ids[s.ID] = true
	}
	if ids["verify.command/test"] || ids["verify.command/go-test"] || !ids["verify.command/lint"] || !ids["verify.command/go-vet"] {
		t.Fatalf("unexpected command deduplication: %v", ids)
	}

	// Uppercase placeholder test script and symlinked package.json must not crash rules.
	r = newRepo(t, "")
	r.write("README.md", "# App\n")
	if runtime.GOOS != "windows" {
		if err := os.Symlink("README.md", "package.json"); err != nil {
			t.Fatal(err)
		}
		r.git("add", "package.json")
		raw = docsRun(t, "project", "rules", "--json")
		if err := json.Unmarshal([]byte(raw), &report); err != nil {
			t.Fatal(err)
		}
		for _, s := range report.Suggestions {
			if strings.HasPrefix(s.ID, "verify.command/") {
				t.Fatalf("symlinked package.json produced command rule: %s", s.ID)
			}
		}
		if err := os.Remove("package.json"); err != nil {
			t.Fatal(err)
		}
	}
	r.write("package.json", `{"scripts":{"test":"ECHO \"Error: NO TEST SPECIFIED\" && exit 1"}}`)
	raw = docsRun(t, "project", "rules", "--json")
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	for _, s := range report.Suggestions {
		if s.ID == "verify.command/test" {
			t.Fatalf("uppercase placeholder test script was not skipped: %s", s.ID)
		}
	}
}

func TestHintsAndBrokenLocalSoueiAndDoctorFallback(t *testing.T) {
	// Broken local Souei must report the local error, not "missing"/"not found".
	newRepo(t, "structure = true\n")
	home := isolatedHome(t)
	if err := os.MkdirAll("node_modules/.bin", 0o700); err != nil {
		t.Fatal(err)
	}
	// Windows has no dangling launcher link: npm leaves a package without its .cmd.
	if runtime.GOOS == "windows" {
		if err := os.MkdirAll("node_modules/@altvoratech/souei", 0o700); err != nil {
			t.Fatal(err)
		}
	} else if err := os.Symlink("/nonexistent/souei", "node_modules/.bin/souei"); err != nil {
		t.Fatal(err)
	}
	// Custom commit-msg + missing pre-push must not suggest setup hooks.
	doctorFile(t, ".git/hooks/commit-msg", "#!/bin/sh\nexit 0\n", 0o700)
	status := docsRun(t, "project")
	if !strings.Contains(status, "cannot run the project's Souei") {
		t.Fatalf("project status hid broken local Souei error: %s", status)
	}
	if strings.Contains(status, "argos project setup hooks") {
		t.Fatalf("project status suggested setup hooks despite custom commit-msg: %s", status)
	}
	soueiOut := guided(t, "q\n", "setup", "souei")
	if !strings.Contains(soueiOut, "cannot run the project's Souei") {
		t.Fatalf("setup souei hid broken local Souei error: %s", soueiOut)
	}

	// Already-connected hints must use scoped commands.
	guided(t, agentAnswers("ynnnn")+"y\n", "setup", "agents")
	setupAgentsOut := guided(t, "n\nn\nn\nn\n", "setup", "agents")
	if !strings.Contains(setupAgentsOut, "argos project update --hooks") {
		t.Fatalf("setup agents printed stale refresh hint: %s", setupAgentsOut)
	}
	guided(t, "y\n", "uninstall", "--project", "claude")
	guided(t, "y\n", "user", "connect", "claude")
	userConnectOut := guided(t, "", "user", "connect", "claude")
	if !strings.Contains(userConnectOut, "argos user update") {
		t.Fatalf("user connect printed stale refresh hint: %s", userConnectOut)
	}

	// Invalid fallback user monitoring config stays labeled as fallback.
	t.Chdir(t.TempDir())
	docsWrite(t, filepath.Join(home, "config/argos/argos.toml"), "invalid = [")
	badOut, badErr := output(t, "doctor")
	if badErr == nil || !strings.Contains(badOut, "Config (user monitoring fallback)") {
		t.Fatalf("invalid fallback not labeled: %q %v", badOut, badErr)
	}
	// Running directly inside ~/.config/argos is not a fallback.
	t.Chdir(filepath.Join(home, "config/argos"))
	docsWrite(t, "argos.toml", "version=1\n[[disk]]\npath='"+filepath.ToSlash(home)+"'\n")
	directOut := docsRun(t, "doctor")
	if strings.Contains(directOut, "fallback") {
		t.Fatalf("direct user config run mislabeled as fallback: %s", directOut)
	}
}

func TestProjectStatusHuskyHooksAndCIDevDependencies(t *testing.T) {
	// Husky "_" hooksPath must not suggest argos project setup hooks.
	r := newRepo(t, "")
	isolatedHome(t)
	r.git("config", "core.hooksPath", ".husky/_")
	r.write("package.json", `{"scripts":{"lint":"private-ci-secret"},"devDependencies":{"@altvoratech/argos":"file:../argos.tgz"}}`)
	out := docsRun(t, "project")
	if strings.Contains(out, "argos project setup hooks") {
		t.Fatalf("suggested setup hooks for Husky _ directory: %s", out)
	}
	if !strings.Contains(out, ".husky/_ may be generated by Husky") || !strings.Contains(out, ".husky/commit-msg") || !strings.Contains(out, ".husky/pre-push") {
		t.Fatalf("missing Husky manual integration hint: %s", out)
	}
	if strings.Contains(out, "argos project setup ci") || !strings.Contains(out, "npm install --save-dev @altvoratech/argos") {
		t.Fatalf("wrong CI hint for non-registry argos devDependency: %s", out)
	}
	if strings.Contains(out, "private-ci-secret") {
		t.Fatalf("leaked package.json value: %s", out)
	}

	// Root-level "_" hooksPath also suppresses setup hooks.
	r.git("config", "core.hooksPath", "_")
	out = docsRun(t, "project")
	if strings.Contains(out, "argos project setup hooks") {
		t.Fatalf("suggested setup hooks for root _ directory: %s", out)
	}

	// Husky v9 layout where .husky/_/commit-msg and .husky/_/pre-push are
	// existing custom stubs still suppresses setup hooks and shows the hint.
	r.git("config", "core.hooksPath", ".husky/_")
	doctorFile(t, ".husky/_/commit-msg", "#!/bin/sh\nexit 0\n", 0o755)
	doctorFile(t, ".husky/_/pre-push", "#!/bin/sh\nexit 0\n", 0o755)
	out = docsRun(t, "project")
	if strings.Contains(out, "argos project setup hooks") {
		t.Fatalf("suggested setup hooks for populated Husky _ directory: %s", out)
	}
	if !strings.Contains(out, ".husky/_ may be generated by Husky") || !strings.Contains(out, ".husky/commit-msg") || !strings.Contains(out, ".husky/pre-push") {
		t.Fatalf("missing Husky manual integration hint for populated _ directory: %s", out)
	}

	// Missing @altvoratech/souei when structure = true suppresses setup ci.
	r = newRepo(t, "structure = true\n")
	r.write("package.json", `{"devDependencies":{"@altvoratech/argos":"^1.0.0"}}`)
	out = docsRun(t, "project")
	if strings.Contains(out, "argos project setup ci") || !strings.Contains(out, "npm install --save-dev @altvoratech/souei") {
		t.Fatalf("wrong CI hint when souei devDependency is missing: %s", out)
	}

	// Invalid, non-string, null, array, and oversized package.json omit setup ci without leaking contents.
	for _, tc := range []struct {
		name, body string
	}{
		{"invalid", `{"devDependencies":private-bad-json`},
		{"non_string_spec", `{"devDependencies":{"@altvoratech/argos":123}}`},
		{"null", `null`},
		{"array", `[]`},
		{"oversized", `{"devDependencies":{"@altvoratech/argos":"^1.0.0","@altvoratech/souei":"^1.0.0"},"pad":"` + strings.Repeat("a", 1<<20) + `"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t, "structure = true\n")
			r.write("package.json", tc.body)
			out := docsRun(t, "project")
			if strings.Contains(out, "argos project setup ci") || !strings.Contains(out, "GitHub Actions: not configured") {
				t.Fatalf("unexpected CI output for %s manifest: %s", tc.name, out)
			}
			if strings.Contains(out, "private-bad-json") {
				t.Fatalf("leaked invalid package.json contents: %s", out)
			}
		})
	}

	// Symlinked package.json must not follow the link or suggest setup ci.
	if runtime.GOOS != "windows" {
		r = newRepo(t, "structure = true\n")
		r.write("target.json", `{"devDependencies":{"@altvoratech/argos":"^1.0.0","@altvoratech/souei":"^1.0.0"},"scripts":{"x":"symlink-secret"}}`)
		if err := os.Symlink("target.json", "package.json"); err != nil {
			t.Fatal(err)
		}
		out = docsRun(t, "project")
		if strings.Contains(out, "argos project setup ci") || !strings.Contains(out, "GitHub Actions: not configured") || strings.Contains(out, "symlink-secret") {
			t.Fatalf("unexpected CI output for symlinked package.json: %s", out)
		}
	}

	// Valid devDependencies without a lockfile, with missing integrity, with an
	// invalid npm-shrinkwrap.json override, or with a symlinked lockfile must
	// refuse setup ci; a valid lockfile enables the hint without writing CIPath.
	const ciDeps = `{"devDependencies":{"@altvoratech/argos":"^1.0.0","@altvoratech/souei":"^1.0.0"}}`
	const validLock = `{"lockfileVersion":3,"packages":{"":` + ciDeps + `,"node_modules/@altvoratech/argos":{"version":"1.0.0","integrity":"sha512-aaa"},"node_modules/@altvoratech/souei":{"version":"1.0.0","integrity":"sha512-bbb"}}}`

	r = newRepo(t, "structure = true\n")
	r.write("package.json", ciDeps)
	out = docsRun(t, "project")
	if strings.Contains(out, "argos project setup ci") || !strings.Contains(out, "package-lock.json") {
		t.Fatalf("expected missing lockfile hint without setup ci: %s", out)
	}

	r.write("package-lock.json", strings.Replace(validLock, "sha512-aaa", "", 1))
	out = docsRun(t, "project")
	if strings.Contains(out, "argos project setup ci") || !strings.Contains(out, "integrity hash") {
		t.Fatalf("expected integrity hash hint without setup ci: %s", out)
	}

	r.write("package-lock.json", validLock)
	r.write("npm-shrinkwrap.json", `{}`)
	out = docsRun(t, "project")
	if strings.Contains(out, "argos project setup ci") || !strings.Contains(out, "npm-shrinkwrap.json") {
		t.Fatalf("expected npm-shrinkwrap.json precedence hint without setup ci: %s", out)
	}
	if err := os.Remove("npm-shrinkwrap.json"); err != nil {
		t.Fatal(err)
	}
	r.git("rm", "--cached", "npm-shrinkwrap.json")

	if err := os.Remove("package-lock.json"); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		r.write("real-lock.json", validLock)
		if err := os.Symlink("real-lock.json", "package-lock.json"); err != nil {
			t.Fatal(err)
		}
		out = docsRun(t, "project")
		if strings.Contains(out, "argos project setup ci") || !strings.Contains(out, "regular file") {
			t.Fatalf("expected symlinked lockfile refusal without setup ci: %s", out)
		}
		if err := os.Remove("package-lock.json"); err != nil {
			t.Fatal(err)
		}
	}

	r.write("package-lock.json", validLock)
	out = docsRun(t, "project")
	if !strings.Contains(out, "GitHub Actions: not configured (optional: argos project setup ci)") {
		t.Fatalf("missing setup ci hint when devDependencies and lockfile are valid: %s", out)
	}
	noSetupFile(t, setup.CIPath)

	// Valid npm-shrinkwrap.json without package-lock.json enables the setup ci hint.
	r = newRepo(t, "")
	const argosOnly = `{"devDependencies":{"@altvoratech/argos":"^1.0.0"}}`
	const validShrinkwrap = `{"lockfileVersion":3,"packages":{"":` + argosOnly + `,"node_modules/@altvoratech/argos":{"version":"1.0.0","integrity":"sha512-aaa"}}}`
	r.write("package.json", argosOnly)
	r.write("npm-shrinkwrap.json", validShrinkwrap)
	out = docsRun(t, "project")
	if !strings.Contains(out, "GitHub Actions: not configured (optional: argos project setup ci)") {
		t.Fatalf("missing setup ci hint with valid npm-shrinkwrap.json: %s", out)
	}
	noSetupFile(t, setup.CIPath)

	// Unreadable package-lock.json suppresses setup ci without leaking path errors.
	// Windows modes cannot take read access away.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		r = newRepo(t, "")
		r.write("package.json", argosOnly)
		r.write("package-lock.json", validShrinkwrap)
		if err := os.Chmod("package-lock.json", 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod("package-lock.json", 0o600) })
		out = docsRun(t, "project")
		if strings.Contains(out, "argos project setup ci") || !strings.Contains(out, "GitHub Actions: not configured\n") || strings.Contains(out, "permission denied") {
			t.Fatalf("unexpected CI output for unreadable lockfile: %s", out)
		}
		_ = os.Chmod("package-lock.json", 0o600)
	}

	// Symlinked or directory CIPath (and symlinked .github parent) must be reported
	// as invalid instead of silently omitted or treated as present.
	r = newRepo(t, "")
	if err := os.MkdirAll(".github/workflows", 0o700); err != nil {
		t.Fatal(err)
	}
	doctorFile(t, "other.yml", "name: other\n", 0o600)
	if runtime.GOOS != "windows" {
		if err := os.Symlink("../../other.yml", setup.CIPath); err != nil {
			t.Fatal(err)
		}
		out = docsRun(t, "project")
		if strings.Contains(out, "present (not validated)") || !strings.Contains(out, "GitHub Actions: .github/workflows/argos.yml must be a regular file, not a link or directory") {
			t.Fatalf("unexpected CI output for symlinked workflow without package.json: %s", out)
		}
		if err := os.Remove(setup.CIPath); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(setup.CIPath, 0o700); err != nil {
		t.Fatal(err)
	}
	out = docsRun(t, "project")
	if strings.Contains(out, "present (not validated)") || !strings.Contains(out, "GitHub Actions: .github/workflows/argos.yml must be a regular file, not a link or directory") {
		t.Fatalf("unexpected CI output for directory workflow without package.json: %s", out)
	}
	if err := os.RemoveAll(".github"); err != nil {
		t.Fatal(err)
	}
	doctorFile(t, "realgh/workflows/argos.yml", "name: fake\n", 0o600)
	dirLink(t, "realgh", ".github")
	out = docsRun(t, "project")
	if strings.Contains(out, "present (not validated)") || !strings.Contains(out, ".github must be a directory, not a file or link") {
		t.Fatalf("unexpected CI output for symlinked .github parent: %s", out)
	}
}

func TestProjectRulesRootSymlinkAndGitFailure(t *testing.T) {
	// Repository root with a tracked symlink en.json next to regular tracked
	// fr.json and es.json must skip verify.same_keys/locales.
	r := newRepo(t, "")
	isolatedHome(t)
	r.write("target.txt", `{"a":"1"}`)
	r.write("fr.json", `{"a":"1"}`)
	r.write("es.json", `{"a":"1"}`)
	if runtime.GOOS != "windows" {
		if err := os.Symlink("target.txt", "en.json"); err != nil {
			t.Fatal(err)
		}
		r.git("add", "en.json")

		raw := docsRun(t, "project", "rules", "--json")
		var report rulesReport
		if err := json.Unmarshal([]byte(raw), &report); err != nil {
			t.Fatal(err)
		}
		for _, s := range report.Suggestions {
			if s.ID == "verify.same_keys/locales" {
				t.Fatalf("root symlink en.json did not skip verify.same_keys/locales: %s", raw)
			}
		}
		if !strings.Contains(strings.Join(report.Skipped, "\n"), "Skipped verify.same_keys/locales:") {
			t.Fatalf("expected skip note for root symlink locale directory, got %v", report.Skipped)
		}
	}

	// dirHasUncheckedJSON and suggestLocaleRules must fail closed when git is
	// unavailable on PATH.
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if !dirHasUncheckedJSON(root, ".", []string{"es.json", "fr.json"}) {
		t.Fatal("dirHasUncheckedJSON returned false when git was unavailable")
	}
	got, notes, err := suggestLocaleRules(root, true, []string{"es.json", "fr.json"}, map[string]bool{}, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("suggestLocaleRules did not fail closed without git: %+v %v", got, err)
	}
	if !strings.Contains(strings.Join(notes, "\n"), "Skipped verify.same_keys/locales:") {
		t.Fatalf("expected skip note when git failed, got %v", notes)
	}
}

func TestProjectRulesLiteralPathspecAndUnreadablePackageJSON(t *testing.T) {
	r := newRepo(t, "")
	isolatedHome(t)
	// Both names are pathspec magic. Windows does not allow ':' in a name.
	dir := ":locales"
	if runtime.GOOS == "windows" {
		dir = "[locales]"
	}
	en, fr := dir+"/en.json", dir+"/fr.json"
	r.write(en, `{"a":"1"}`)
	r.write(fr, `{"a":"1"}`)
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// docscan.SafePath excludes ':' paths from rules scans, while
	// dirHasUncheckedJSON still handles them literally via GIT_LITERAL_PATHSPECS=1.
	if dirHasUncheckedJSON(root, dir, []string{en, fr}) {
		t.Fatal("dirHasUncheckedJSON failed to treat the directory literally")
	}
	if !dirHasUncheckedJSON(root, dir, []string{en}) {
		t.Fatal("dirHasUncheckedJSON missed untracked-from-verified fr.json")
	}

	// Windows modes cannot take read access away.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		r = newRepo(t, "")
		r.write("go.mod", "module example\n")
		r.write("package.json", `{"scripts":{"lint":"eslint"}}`)
		if err := os.Chmod("package.json", 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod("package.json", 0o600) })
		raw := docsRun(t, "project", "rules", "--json")
		var report rulesReport
		if err := json.Unmarshal([]byte(raw), &report); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.Join(report.Skipped, "\n"), "Skipped package.json commands:") {
			t.Fatalf("expected skip note for unreadable package.json: %v", report.Skipped)
		}
		foundVet := false
		for _, s := range report.Suggestions {
			if s.ID == "verify.command/go-vet" {
				foundVet = true
			}
		}
		if !foundVet {
			t.Fatalf("unreadable package.json suppressed unrelated go-vet suggestion: %s", raw)
		}
		_ = os.Chmod("package.json", 0o600)
	}
}

func TestProjectRulesRejectsInvalidLocaleFilesAndChecksCommandEquivalents(t *testing.T) {
	r := newRepo(t, "")
	isolatedHome(t)
	r.write("arrays/en.json", `[]`)
	r.write("arrays/fr.json", `[]`)
	r.write("nulls/en.json", `null`)
	r.write("nulls/fr.json", `null`)
	r.write("broken/en.json", `{private-locale-secret`)
	r.write("broken/fr.json", `{"a":"1"}`)
	r.write("valid/en.json", `{"a":"1"}`)
	r.write("valid/fr.json", `{}`)
	r.write("big/en.json", `{"pad":"`+strings.Repeat("x", 1<<20)+`"}`)
	r.write("big/fr.json", `{"a":"1"}`)
	r.write("real/en.json", `{"a":"1"}`)
	r.write("real/fr.json", `{"a":"1"}`)
	r.write("linked/fr.json", `{"a":"1"}`)
	// File links need a privilege on Windows. The directory link below does not.
	fileLinks := runtime.GOOS != "windows"
	if fileLinks {
		if err := os.Symlink("../real/en.json", "linked/en.json"); err != nil {
			t.Fatal(err)
		}
		r.git("add", "linked/en.json")
		r.write("linkedmixed/fr.json", `{"a":"1"}`)
		r.write("linkedmixed/es.json", `{"a":"1"}`)
		if err := os.Symlink("../real/en.json", "linkedmixed/en.json"); err != nil {
			t.Fatal(err)
		}
		r.git("add", "linkedmixed/en.json")
	}
	r.write("linkeddir/en.json", `{"a":"1"}`)
	r.write("linkeddir/fr.json", `{"a":"1"}`)
	if err := os.RemoveAll("linkeddir"); err != nil {
		t.Fatal(err)
	}
	dirLink(t, "real", "linkeddir")

	raw := docsRun(t, "project", "rules", "--json")
	if strings.Contains(raw, "private-locale-secret") {
		t.Fatalf("leaked broken locale contents: %s", raw)
	}
	var report rulesReport
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, s := range report.Suggestions {
		ids[s.ID] = true
	}
	skippedText := strings.Join(report.Skipped, "\n")
	for _, bad := range []string{"arrays", "nulls", "broken", "big", "linked", "linkedmixed", "linkeddir"} {
		if ids["verify.same_keys/"+bad] {
			t.Errorf("unexpected locale rule for %s in %v", bad, ids)
		}
	}
	noted := []string{"arrays", "nulls", "broken", "big"}
	if fileLinks {
		noted = append(noted, "linkedmixed")
	}
	for _, bad := range noted {
		if !strings.Contains(skippedText, "Skipped verify.same_keys/"+bad+":") {
			t.Errorf("expected explicit skip note for %s, got %v", bad, report.Skipped)
		}
	}
	if !ids["verify.same_keys/valid"] || !ids["verify.same_keys/real"] {
		t.Fatalf("missing valid locale rules in %v", ids)
	}
	// Directly verify suggestLocaleRules rejects symlinked files and directories
	// even if passed paths bypassing docscan's symlink filter.
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	candidates, links := []string{"linkeddir/en.json", "linkeddir/fr.json"}, []string{"linkeddir"}
	if fileLinks {
		candidates, links = append(candidates, "linked/en.json", "linked/fr.json"), append(links, "linked")
	}
	directOut, directNotes, err := suggestLocaleRules(root, false, candidates, map[string]bool{}, nil)
	if err != nil || len(directOut) != 0 {
		t.Fatalf("suggestLocaleRules accepted symlinked locale candidates: %+v %v", directOut, err)
	}
	directSkipped := strings.Join(directNotes, "\n")
	for _, bad := range links {
		if !strings.Contains(directSkipped, "Skipped verify.same_keys/"+bad+":") {
			t.Errorf("expected direct skip note for %s, got %v", bad, directNotes)
		}
	}

	// pnpm, yarn, and bun script shorthand deduplicates lint, typecheck, and test.
	for _, tc := range []struct{ lock, pm string }{
		{"pnpm-lock.yaml", "pnpm"},
		{"yarn.lock", "yarn"},
		{"bun.lock", "bun"},
	} {
		t.Run(tc.pm, func(t *testing.T) {
			r := newRepo(t, `
[[verify.command]]
name = "l"
run = "`+tc.pm+` lint"
[[verify.command]]
name = "tc"
run = "`+tc.pm+` typecheck"
[[verify.command]]
name = "t"
run = "`+tc.pm+` test"
`)
			r.write(tc.lock, "")
			r.write("package.json", `{"scripts":{"lint":"eslint","typecheck":"tsc","test":"vitest"}}`)
			raw := docsRun(t, "project", "rules", "--json")
			var report rulesReport
			if err := json.Unmarshal([]byte(raw), &report); err != nil {
				t.Fatal(err)
			}
			for _, s := range report.Suggestions {
				if strings.HasPrefix(s.ID, "verify.command/") {
					t.Fatalf("%s shorthand did not suppress %s", tc.pm, s.ID)
				}
			}
		})
	}

	// Full-suite go test variants suppress go-test; filtered/unsafe ones do not.
	for _, cmd := range []string{
		"go test ./...",
		"go test -race -count=1 ./...",
		"go test -count 1 -race ./...",
		"go test -v ./...",
		"go test ./... -v",
		"go test -coverprofile=cover.out -race ./...",
		"go test -json -failfast ./...",
		"go test -race -count=1 -mod=readonly ./...",
		"go test -trimpath -race ./...",
	} {
		if !isFullGoTest(cmd) {
			t.Errorf("isFullGoTest(%q) = false, want true", cmd)
		}
	}
	for _, cmd := range []string{
		"go test -run TestFoo ./...",
		"go test -race ./... -run=TestFoo",
		"go test -skip TestSlow ./...",
		"go test -test.run TestFoo ./...",
		"go test -test.skip=TestSlow ./...",
		"go test -short ./...",
		"go test -count=0 ./...",
		"go test -tags=integration ./...",
		"go test -mod=vendor ./...",
		"go test -vet=off ./...",
		"go test ./internal/...",
		"go test -v",
		"go test -timeout ./...",
		"go test -timeout -run TestFoo ./...",
		"go test -race -v ./... && true",
		"go test -race -count=1 ./... \\",
		"go test -race\n-count=1 ./...",
		"go test -race ./... ./extra",
		"go test -race -- ./...",
	} {
		if isFullGoTest(cmd) {
			t.Errorf("isFullGoTest(%q) = true, want false", cmd)
		}
	}

	// End-to-end check: go test -race -count=1 ./... suppresses go-test,
	// while go test -run TestSmoke ./... keeps go-test suggested.
	r = newRepo(t, `
[[verify.command]]
name = "ci"
run = "go test -race -count=1 ./..."
`)
	r.write("go.mod", "module example\n")
	raw = docsRun(t, "project", "rules", "--json")
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	for _, s := range report.Suggestions {
		if s.ID == "verify.command/go-test" {
			t.Fatalf("go test -race -count=1 ./... did not suppress go-test")
		}
	}
	r = newRepo(t, `
[[verify.command]]
name = "smoke"
run = "go test -run TestSmoke ./..."
`)
	r.write("go.mod", "module example\n")
	raw = docsRun(t, "project", "rules", "--json")
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	foundGoTest := false
	for _, s := range report.Suggestions {
		if s.ID == "verify.command/go-test" {
			foundGoTest = true
		}
	}
	if !foundGoTest {
		t.Fatalf("filtered go test -run TestSmoke ./... suppressed go-test: %s", raw)
	}

	// Multiline shell scripts with embedded newlines must not collapse into single-line matches.
	r = newRepo(t, `
[[verify.command]]
name = "split-test"
run = "go test\n./..."
[[verify.command]]
name = "split-vet"
run = "go\nvet\n./..."
[[verify.command]]
name = "split-lint"
run = "pnpm\nlint"
`)
	r.write("go.mod", "module example\n")
	r.write("pnpm-lock.yaml", "")
	r.write("package.json", `{"scripts":{"lint":"eslint"}}`)
	raw = docsRun(t, "project", "rules", "--json")
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	ids = map[string]bool{}
	for _, s := range report.Suggestions {
		ids[s.ID] = true
	}
	for _, want := range []string{"verify.command/go-test", "verify.command/go-vet", "verify.command/lint"} {
		if !ids[want] {
			t.Errorf("multiline script falsely suppressed %s in %v", want, ids)
		}
	}

	// A TOML multiline string with only outer newlines still matches a single-line command.
	r = newRepo(t, `
[[verify.command]]
name = "padded"
run = """
  go test -race -count=1 ./...
"""
`)
	r.write("go.mod", "module example\n")
	raw = docsRun(t, "project", "rules", "--json")
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatal(err)
	}
	for _, s := range report.Suggestions {
		if s.ID == "verify.command/go-test" {
			t.Fatalf("outer-newline go test -race -count=1 ./... did not suppress go-test")
		}
	}
}
