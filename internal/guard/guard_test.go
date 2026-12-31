package guard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/altvoratech/argos/internal/lang"
)

func TestEventsOfAnAgent(t *testing.T) {
	dir, s := t.TempDir(), Store{Dir: t.TempDir()}
	os.Mkdir(filepath.Join(dir, ".git"), 0o700)
	ask := func(event Event, want string) {
		t.Helper()
		event.Cwd = dir
		if event.Session == "" {
			event.Session = "main"
		}
		answer, err := Handle(t.Context(), s, event)
		got := ""
		if answer.Specific != nil {
			got = answer.Specific.Decision
		}
		if err != nil || got != want {
			t.Errorf("%s %s: got %q, want %q (%v)", event.Tool, event.Input, got, want, err)
		}
	}
	tool := func(name, input string) Event {
		return Event{Name: "PreToolUse", Tool: name, Input: json.RawMessage(input)}
	}
	write := tool("Write", `{"file_path":"a.ts"}`)
	script := tool("edit", `{"input":"@@`+`:open a.ts\n@@`+`:find\nx"}`)
	ask(write, "")
	ask(Event{Name: "UserPromptSubmit", Prompt: "analise, não execute mudanças"}, "")
	ask(write, "deny")
	ask(script, "deny")
	ask(tool("write", `{"path":"local://plan.md"}`), "")
	ask(tool("Read", `{"file_path":"a.ts"}`), "")
	ask(tool("eval", `{"code":"print(1)"}`), "")
	other := write
	other.Session = "other"
	ask(other, "")
	ask(Event{Name: "Stop"}, "")
	ask(write, "deny")
	ask(Event{Name: "UserPromptSubmit", Prompt: "vamos para a etapa 3"}, "")
	ask(write, "")
	ask(script, "")

	// Rules that cannot be read may be the ones that forbid it.
	os.WriteFile(filepath.Join(dir, "argos.toml"), []byte("version = 1\n[guard]\nunknown = 1\n"), 0o600)
	ask(write, "ask")
	if _, err := Handle(t.Context(), s, Event{Name: "PreToolUse", Session: "main", Cwd: dir, Tool: "edit", Input: json.RawMessage(`{"input":"?"}`)}); err == nil {
		t.Error("an edit without a file must not pass")
	}
}

func TestDenyBeforeApproval(t *testing.T) {
	root := skillProject(t, logRules+`
[[guard.create]]
name = "hooks"
files = ["scripts/hooks/**"]
[[guard.deny]]
name = "parallel"
files = ["argos-*.toml", "argos.*.toml", "argos_*.toml"]
on = ["create"]
message = "Keep one configuration."
[[guard.deny]]
name = "reset"
command = '^supabase\s+db\s+reset\b'
[[guard.deny]]
name = "off"
files = ["**"]
enabled = false
`)
	store := Store{Dir: t.TempDir()}
	e := Event{Name: "PreToolUse", Adapter: "omp", Session: "one", Audit: true, Cwd: root, Tool: "write",
		Input: json.RawMessage(`{"path":"scripts/hooks/argos-ui.toml","content":"private-content"}`)}
	block := func(rule string) {
		t.Helper()
		answer, err := Handle(t.Context(), store, e)
		out := answer.Specific
		if err != nil || out == nil || out.Decision != "deny" || !strings.Contains(out.Reason, rule) ||
			out.Create != nil || strings.Contains(out.Reason, "private-") || strings.Contains(out.Reason, "create/hooks") {
			t.Fatalf("expected %s without approval or input disclosure: %+v %v", rule, out, err)
		}
	}
	block("Keep one configuration.")
	if err := store.Set(Permission{Project: root, Rule: "create/hooks", Until: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	e.Agent = "worker"
	block("deny/parallel")
	e.Input = json.RawMessage(`{"path":"scripts/hooks/check.js","content":"ok"}`)
	if answer, err := Handle(t.Context(), store, e); err != nil || answer.Specific == nil || answer.Specific.Decision != "" {
		t.Fatalf("unrelated write must still use the grant: %+v %v", answer.Specific, err)
	}
	e.Input = json.RawMessage(`{"path":"argos.toml","content":"version=1"}`)
	block("self-defense")
	e.Input = json.RawMessage(`{"path":".omp/extensions/argos.ts"}`)
	block("self-defense")
	e.Tool = "bash"
	e.Input, _ = json.Marshal(map[string]string{"command": "supabase db reset --private-argument", "cwd": t.TempDir()})
	block("deny/reset")
	data, err := os.ReadFile(filepath.Join(root, ".argos/logs/omp/one.jsonl"))
	log := string(data)
	if err != nil || !strings.Contains(log, `"deny/parallel"`) || !strings.Contains(log, `"deny/reset"`) ||
		strings.Contains(log, "private-") || strings.Contains(log, "argos-ui") || strings.Contains(log, `"approval"`) {
		t.Fatalf("expected metadata-only denials: %s %v", log, err)
	}
}

func TestDisabledDenialDoesNotLockConfiguration(t *testing.T) {
	root := skillProject(t, `version = 1
[[guard.deny]]
name = "hooks"
files = ["scripts/hooks/**"]
enabled = false
`)
	store := Store{Dir: t.TempDir()}
	e := Event{Name: "PreToolUse", Cwd: root, Session: "one", Tool: "write", Input: json.RawMessage(`{"path":"scripts/hooks/new.sh"}`)}
	expectGuard(t, store, e, "")
	e.Input = json.RawMessage(`{"path":"argos.toml"}`)
	if answer, err := Handle(t.Context(), store, e); err != nil || answer.Specific == nil || answer.Specific.Decision != "ask" {
		t.Fatalf("disabled rule changed normal configuration prompt: %+v %v", answer.Specific, err)
	}
}

func TestDenyProposedContentPerTarget(t *testing.T) {
	root := skillProject(t, `version = 1
[[guard.deny]]
name = "parallel-content"
files = ["*.toml"]
except = ["./sample.toml"]
pattern = '(?m)^\s*\[{1,2}\s*(verify|guard)\s*(\.|\])'
[[guard.deny]]
name = "private"
pattern = 'private-value'
[[guard.deny]]
name = "remove"
files = ["old.txt"]
on = ["delete"]
`)
	store := Store{Dir: t.TempDir()}
	for _, tc := range []struct{ tool, input, want string }{
		{"write", `{"path":"scripts/hooks/validacao.toml","content":"version=1\n[[verify.forbid]]"}`, "deny/parallel-content"},
		{"write", `{"path":"sample.toml","content":"[verify]"}`, ""},
		{"write", `{"path":"sub/sample.toml","content":"[guard.skills]"}`, "deny/parallel-content"},
		{"write", `{"path":"settings.toml","content":"[other]"}`, ""},
		{"write", `{"path":"unknown.toml"}`, "deny/parallel-content"},
		{"write", `{"path":"empty.toml","content":""}`, ""},
		{"edit", `{"file_path":"safe.txt","old_string":"private-value","new_string":""}`, ""},
		{"edit", `{"path":"a.toml","edits":[{"newText":"ok"},{"newText":"[verify]"}]}`, "deny/parallel-content"},
		{"multiedit", `{"file_path":"a.txt","edits":[{"new_string":"private-value"}]}`, "deny/private"},
		{"edit", `{"input":"@@` + `:open a.toml\n@@` + `:find\n[verify]\n@@` + `:rep\n[other]\n@@` + `:open b.md\n@@` + `:find\nx\n@@` + `:after\n[verify]"}`, ""},
		{"edit", `{"input":"@@` + `:open a.toml\n@@` + `:find\nx\n@@` + `:repn\n[[guard.deny]]"}`, "deny/parallel-content"},
		{"apply_patch", `{"input":"*** Begin Patch\n*** Update File: a.toml\n-[verify]\n+[other]\n*** Add File: b.md\n+[verify]\n*** End Patch"}`, ""},
		{"apply_patch", `{"input":"*** Add File: b.md\n+safe\n*** Add File: a.toml\n+[verify]"}`, "deny/parallel-content"},
		{"apply_patch", `{"input":"*** Update File: old.txt\n*** Move to: b.md\n+safe"}`, "deny/remove"},
		{"apply_patch", `{"input":"*** Delete File: old.txt"}`, "deny/remove"},
		{"read", `{"path":"a.toml"}`, ""},
	} {
		expectGuard(t, store, Event{Name: "PreToolUse", Cwd: root, Session: "one", Tool: tc.tool, Input: json.RawMessage(tc.input)}, tc.want)
	}
}

func TestOnlySingleProjectCreatesCanBeRemembered(t *testing.T) {
	root, s := t.TempDir(), Store{Dir: t.TempDir()}
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	const rules = `version = 1
[[guard.create]]
name = "services"
files = ["services/**"]
[[guard.create]]
name = "review"
files = ["services/db.ts"]
`
	if err := os.WriteFile(filepath.Join(root, "argos.toml"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	ask := func(adapter, tool, input string) *Specific {
		t.Helper()
		reply, err := Handle(t.Context(), s, Event{
			Name: "PreToolUse", Session: "one", Cwd: root, Adapter: adapter, Tool: tool, Input: json.RawMessage(input),
		})
		if err != nil || reply.Specific == nil || reply.Specific.Decision != "ask" {
			t.Fatalf("%s %s: expected approval, got %+v, %v", adapter, tool, reply.Specific, err)
		}
		return reply.Specific
	}
	const input = `{"path":"services/a.ts"}`
	first := ask("omp", "write", input)
	if first.Create == nil || first.Create.Folder != "services" || first.Create.Rule != "create/services" {
		t.Fatalf("missing approval scope: %+v", first)
	}
	mixed := ask("omp", "write", `{"path":"services/db.ts"}`)
	if mixed.Create != nil || !strings.Contains(mixed.Reason, "create/services") || !strings.Contains(mixed.Reason, "create/review") {
		t.Fatalf("a combined prompt should show both risks without a session option: %+v", mixed)
	}
	if ask("", "Write", input).Create != nil || ask("omp", "bash", `{"command":"touch services/a.ts"}`).Create != nil {
		t.Fatal("only the OMP write tool can offer a session grant")
	}
	script := ask("omp", "eval", `{"code":"p.unlink(); subprocess.run(private_input)"}`)
	if script.Create != nil || strings.Contains(script.Reason, "private_input") ||
		!strings.Contains(script.Reason, "delete files") || !strings.Contains(script.Reason, "run other commands") {
		t.Fatalf("missing or unsafe script description: %+v", script)
	}
}

// Messages of real sessions.
func TestOrdersForNoChanges(t *testing.T) {
	for text, want := range map[string]bool{
		"faça uma analise no projeto. NAO execute mudanças.":          true,
		"vamos fazer a etapa 2. NAO execute mudanças ainda.":          true,
		"NÃO EXECUTE NENHUM TIPO DE AÇÃO enquanto eu leio":            true,
		"não execute nenhum comando ou código":                        true,
		"my-agent-v2 continue nao modifique mas voce acha que da":     true,
		"guardian. nao modifique o codiog":                            true,
		"analisa, mas nao altere nada":                                true,
		"Do NOT implement - just return the plan":                     true,
		"modo somente leitura":                                        true,
		"as bordas , o logo nao muda, comece por eles":                false,
		"nao mude a cor do botão, corrija o alinhamento":              false,
		"adicionar uma transformação sem mexer nos json atuais":       false,
		"o correto era o chat nao mudar abruptamente":                 false,
		"faça a comparação. mas nao execute push ou restaure":         false,
		"Não execute operações destrutivas sem autorização":           false,
		"POIS ESSA CAMADA O CHAT NAO IMPLEMENTOU. NECESSARIO REVISAR": false,
		"se o guardian nao executa como ele pode negar?":              false,
		"corrija o texto:\n> não execute mudanças\n":                  false,
	} {
		if got := handsOff.MatchString(pasted.ReplaceAllString(text, "")); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
}

func TestOrderHoldsUntilTheNextMessage(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	say := func(text string, want bool) {
		t.Helper()
		if got, err := s.prompt("s1", text); err != nil || got != want {
			t.Errorf("%q: %v %v", text, got, err)
		}
	}
	say("analise. não execute mudanças", true)
	say("olha também o header", true) // Sent while the agent works.
	say("agora pode implementar", false)
	say("não altere nada", true)
	if err := s.stopped("s1"); err != nil {
		t.Fatal(err)
	}
	if on, _ := s.readOnly("s1"); !on {
		t.Error("the order must hold until the user speaks")
	}
	say("vamos para a etapa 3", false)
	if on, _ := s.readOnly("s2"); on {
		t.Error("another session is not concerned")
	}
	if _, err := s.prompt("../x", "a"); err == nil {
		t.Error("a session is not a path")
	}
}

// The language changes what the user reads, never the decision or the name of the rule.
func TestPortugueseReasonKeepsTheDecision(t *testing.T) {
	lang.Use(lang.Portuguese)
	t.Cleanup(func() { lang.Use(lang.English) })
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, ".git"), 0o700)
	os.WriteFile(filepath.Join(dir, "argos.toml"), []byte("version = 1\n[[guard.deny]]\nname = \"x\"\nfiles = [\"x\"]\n"), 0o600)
	answer, err := Handle(t.Context(), Store{Dir: t.TempDir()}, Event{Name: "PreToolUse", Session: "main", Scope: "global", Cwd: dir,
		Tool: "Write", Input: json.RawMessage(`{"file_path":"argos.toml","content":"x"}`)})
	if err != nil || answer.Specific == nil || answer.Specific.Decision != "deny" {
		t.Fatalf("got %+v, %v", answer.Specific, err)
	}
	if got := answer.Specific.Reason; !strings.HasPrefix(got, "Argos [global] (self-defense): Só você pode mudar") || !strings.Contains(got, "argos.toml") {
		t.Errorf("reason: %s", got)
	}
}
