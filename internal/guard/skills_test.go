package guard

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/docscan"
	"github.com/altvoratech/argos/internal/setup"
	"github.com/altvoratech/argos/internal/skills"
)

const skillRules = `version = 1
[guard.skills]
enabled = true
on_missing = "deny"
[[guard.skills.require]]
name = "schema"
files = ["src/**"]
skills = ["db"]
message = "Consult the schema rules."
`

const skillDoc = "---\nname: db\ndescription: Read first.\n---\nChange migrations carefully.\n"
const skillPath = ".agents/skills/db/SKILL.md"

func skillFile(t *testing.T, root, name, text string) {
	t.Helper()
	file := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func skillProject(t *testing.T, rules string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	skillFile(t, root, "argos.toml", rules)
	skillFile(t, root, skillPath, skillDoc)
	skillFile(t, root, "src/schema.ts", "old")
	return root
}

func readSkill(root string) Event {
	result, _ := json.Marshal(map[string]any{"type": "text", "file": map[string]string{"content": skillDoc}})
	return Event{Name: "PostToolUse", Session: "one", Cwd: root, Tool: "Read", Input: json.RawMessage(`{"file_path":"` + skillPath + `"}`), Result: result}
}

func changeSchema(root string) Event {
	return Event{Name: "PreToolUse", Session: "one", Cwd: root, Tool: "Edit", Input: json.RawMessage(`{"file_path":"src/schema.ts"}`)}
}

func expectGuard(t *testing.T, store Store, event Event, want string) {
	t.Helper()
	answer, err := Handle(t.Context(), store, event)
	if err != nil {
		t.Fatal(err)
	}
	if want == "" && answer.Specific == nil {
		return
	}
	if want == "" || answer.Specific == nil || answer.Specific.Decision != "deny" || !strings.Contains(answer.Specific.Reason, want) {
		t.Fatalf("%s %s: wanted %q, got %+v", event.Tool, event.Input, want, answer.Specific)
	}
}

func TestScannedContextBeforeMatchingAction(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command("git", "init", "-q", root)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	rules := strings.Replace(skillRules, `["db"]`, `["argos"]`, 1)
	rules = strings.Replace(rules, "enabled = true", "enabled = true\ncheck_context = true", 1)
	skillFile(t, root, "argos.toml", rules)
	skillFile(t, root, "src/schema.ts", "first")
	skillFile(t, root, "docs/schema.md", "current")
	store := Store{Dir: t.TempDir()}
	edit := changeSchema(root)
	expectGuard(t, store, edit, "argos docs status")
	c, err := config.Load(filepath.Join(root, "argos.toml"))
	if err != nil {
		t.Fatal(err)
	}
	install := func() Event {
		t.Helper()
		report, err := docscan.Analyze(t.Context(), root, "", c.Verify, false)
		if err != nil {
			t.Fatal(err)
		}
		plan := setup.New(root)
		if err := skills.PlanContext(plan, c, report, ""); err != nil {
			t.Fatal(err)
		}
		if err := plan.Apply(); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(root, skills.GeneratedPath))
		if err != nil {
			t.Fatal(err)
		}
		post := readSkill(root)
		post.Input, _ = json.Marshal(map[string]string{"path": skills.GeneratedPath})
		post.Result, _ = json.Marshal(map[string]string{"content": string(data)})
		return post
	}
	read := install()
	expectGuard(t, store, edit, "Read the entire "+skills.GeneratedPath)
	expectGuard(t, store, read, "")
	expectGuard(t, store, edit, "")
	skillFile(t, root, "src/schema.ts", "second")
	expectGuard(t, store, edit, "")
	skillFile(t, root, "docs/schema.md", "changed")
	other := edit
	other.Input = json.RawMessage(`{"file_path":"docs/schema.md"}`)
	expectGuard(t, store, other, "")
	expectGuard(t, store, edit, "--scan")
	updated := install()
	expectGuard(t, store, read, "")
	expectGuard(t, store, edit, skills.GeneratedPath)
	expectGuard(t, store, updated, "")
	expectGuard(t, store, edit, "")
	skillFile(t, root, "src/new.ts", "new")
	expectGuard(t, store, edit, "--scan")
}

func TestSkillAsksUserWithoutGrantingAccess(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	rules := strings.Replace(skillRules, "on_missing = \"deny\"\n", "", 1)
	root := skillProject(t, rules)
	edit := changeSchema(root)
	for range 2 {
		answer, err := Handle(t.Context(), s, edit)
		if err != nil || answer.Specific == nil || answer.Specific.Decision != "ask" ||
			!strings.Contains(answer.Specific.Reason, skillPath) {
			t.Fatalf("expected a fresh choice about the missing read: %+v %v", answer.Specific, err)
		}
	}
	order := Event{Name: "UserPromptSubmit", Session: "one", Prompt: "do not change anything"}
	if answer, err := Handle(t.Context(), s, order); err != nil || answer.Specific == nil || answer.Specific.Context == "" {
		t.Fatalf("agent was not informed of the user's restriction: %+v %v", answer.Specific, err)
	}
	expectGuard(t, s, edit, "read-only")
	expectGuard(t, s, Event{Name: "UserPromptSubmit", Session: "one", Prompt: "go ahead"}, "")
	expectGuard(t, s, readSkill(root), "")
	expectGuard(t, s, edit, "")
}

func TestSkillRequiresFullSuccessfulRead(t *testing.T) {
	root := skillProject(t, skillRules)
	s := Store{Dir: t.TempDir()}
	post, edit := readSkill(root), changeSchema(root)
	for range 6 {
		expectGuard(t, s, edit, skillPath)
	}
	for _, change := range []func(*Event){
		func(e *Event) { e.Name = "PreToolUse" },
		func(e *Event) { e.Name = "PostToolUseFailure" },
		func(e *Event) { e.Failed = true },
		func(e *Event) { e.Result = nil },
		func(e *Event) { e.Result = json.RawMessage(`{"file":{"content":"Change migrations carefully."}}`) },
		func(e *Event) { e.Input = json.RawMessage(`{"file_path":"tmp/skills/db/SKILL.md"}`) },
		func(e *Event) {
			e.Tool = "Skill"
			e.Input = json.RawMessage(`{"skill":"db"}`)
			e.Result = json.RawMessage(`{"success":true}`)
		},
	} {
		bad := post
		change(&bad)
		expectGuard(t, s, bad, "")
		expectGuard(t, s, edit, skillPath)
	}
	expectGuard(t, s, post, "")
	expectGuard(t, s, edit, "")
	other := edit
	other.Agent = "worker"
	expectGuard(t, s, other, skillPath)
	other.Agent, other.Session = "", "two"
	expectGuard(t, s, other, skillPath)
	expectGuard(t, s, changeSchema(skillProject(t, skillRules)), skillPath)
	skillFile(t, root, skillPath, skillDoc+"New instructions.")
	expectGuard(t, s, post, "") // Delayed response for a previous version.
	expectGuard(t, s, edit, skillPath)
	skillFile(t, root, skillPath, skillDoc)
	expectGuard(t, s, edit, skillPath)
	expectGuard(t, s, post, "")
	expectGuard(t, s, Event{Name: "SessionStart", Source: "compact", Session: "one"}, "")
	expectGuard(t, s, edit, skillPath)
	expectGuard(t, s, post, "")
	expectGuard(t, s, edit, "")
	expectGuard(t, s, Event{Name: "SessionEnd", Session: "one"}, "")
	expectGuard(t, s, edit, skillPath)
}

func TestSkillOptInAndDefense(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	root := skillProject(t, strings.Replace(skillRules, "enabled = true", "enabled = false", 1))
	post, edit := readSkill(root), changeSchema(root)
	expectGuard(t, s, post, "")
	expectGuard(t, s, edit, "")
	skillFile(t, root, "argos.toml", strings.Replace(skillRules, "src/**", "**", 1)+"on=['read','write']\n")
	read := edit
	read.Tool = "Read"
	expectGuard(t, s, read, "skill/schema")
	read.Input = post.Input
	expectGuard(t, s, read, "")
	expectGuard(t, s, post, "")
	expectGuard(t, s, edit, "")
	for _, path := range []string{"argos.toml", skillPath, ".claude/skills/db/SKILL.md", ".omp/extensions/argos.ts", ".claude/settings.json", filepath.Join(s.Dir, "skills/one.json")} {
		write := edit
		write.Input, _ = json.Marshal(map[string]string{"file_path": path})
		expectGuard(t, s, write, "self-defense")
	}
	read.Input = json.RawMessage(`{"file_path":".env"}`)
	expectGuard(t, s, read, "secret")
	if err := os.Remove(filepath.Join(root, skillPath)); err != nil {
		t.Fatal(err)
	}
	expectGuard(t, s, edit, "missing or invalid")
}

func TestConcurrentSkillLimitAndUnreadableState(t *testing.T) {
	root := skillProject(t, strings.Replace(skillRules, "enabled = true", "enabled = true\nmax_uses = 1", 1))
	s := Store{Dir: t.TempDir()}
	expectGuard(t, s, readSkill(root), "")
	edit := changeSchema(root)
	type result struct {
		answer Answer
		err    error
	}
	results := make(chan result, 4)
	for range cap(results) {
		go func() {
			answer, err := Handle(t.Context(), s, edit)
			results <- result{answer, err}
		}()
	}
	allowed := 0
	for range cap(results) {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.answer.Specific == nil {
			allowed++
		} else if r.answer.Specific.Decision != "deny" {
			t.Fatalf("unexpected permission: %+v", r.answer.Specific)
		}
	}
	if allowed != 1 {
		t.Fatalf("allowed %d simultaneous writes with one use left", allowed)
	}
	skillFile(t, s.Dir, "skills/one.json", "{")
	expectGuard(t, s, edit, "Cannot verify")
}

func TestSkillExpiryAndMultipleRequirements(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	settings := "enabled = true\nmax_uses = 1\non_compact = 'off'"
	rules := strings.Replace(skillRules, "enabled = true", settings, 1)
	root := skillProject(t, strings.Replace(rules, `["db"]`, `["db", "ui"]`, 1))
	post, edit := readSkill(root), changeSchema(root)
	post.Agent, edit.Agent = "worker", "worker"
	post.Tool = "read"
	post.Input, _ = json.Marshal(map[string]string{"path": filepath.Join(root, skillPath)})
	post.Result, _ = json.Marshal(map[string]string{"content": strings.TrimSuffix(skillDoc, "\n")})
	expectGuard(t, s, post, "")
	expectGuard(t, s, edit, "skill ui")
	doc := strings.Replace(skillDoc, "name: db", "name: ui", 1)
	skillFile(t, root, ".claude/skills/ui/SKILL.md", doc)
	ui := post
	ui.Tool, ui.Input = "Skill", json.RawMessage(`{"skill":"ui"}`)
	ui.Result, _ = json.Marshal(map[string]string{"content": doc})
	expectGuard(t, s, ui, "")
	expectGuard(t, s, Event{Name: "SessionStart", Source: "compact", Session: "one"}, "")
	multi := edit
	multi.Tool, multi.Input = "Bash", json.RawMessage(`{"command":"echo x > src/a.ts; echo y > src/b.ts"}`)
	expectGuard(t, s, multi, "")
	expectGuard(t, s, edit, skillPath)
	skillFile(t, root, "argos.toml", strings.Replace(skillRules, "enabled = true", "enabled = true\nmax_age = '1ns'", 1))
	expectGuard(t, s, post, "")
	expectGuard(t, s, edit, skillPath)
}
