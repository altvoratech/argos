package guard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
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
		"o correto era o ciel nao mudar abruptamente":                 false,
		"faça a comparação. mas nao execute push ou restaure":         false,
		"Não execute operações destrutivas sem autorização":           false,
		"POIS ESSA CAMADA O CIEL NAO IMPLEMENTOU. NECESSARIO REVISAR": false,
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
	if on, _ := s.readOnly("s1", "/"); !on {
		t.Error("the order must hold until the user speaks")
	}
	say("vamos para a etapa 3", false)
	if on, _ := s.readOnly("s2", "/"); on {
		t.Error("another session is not concerned")
	}
	if _, err := s.prompt("../x", "a"); err == nil {
		t.Error("a session is not a path")
	}
}
