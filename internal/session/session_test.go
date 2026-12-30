package session

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const header = `{"type":"title","title":"x"}
{"type":"session","id":"s","timestamp":"2026-01-01T10:00:00Z","cwd":"/app"}
`

func answer(id, parent, usage, content string) string {
	return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","timestamp":"2026-01-01T10:00:00Z","message":{"role":"assistant","model":"m","ttft":1500,"contextSnapshot":{"nonMessageTokens":100},"usage":{` + usage + `},"content":[` + content + `]}}` + "\n"
}

func result(id, parent, call, text string) string {
	return `{"type":"message","id":"` + id + `","parentId":"` + parent + `","timestamp":"2026-01-01T10:00:00Z","message":{"role":"toolResult","toolCallId":"` + call + `","toolName":"read","content":[{"type":"text","text":"` + text + `"}]}}` + "\n"
}

func call(id, path string) string {
	return `{"type":"toolCall","id":"` + id + `","name":"read","arguments":{"path":"` + path + `"}}`
}

func TestMeasure(t *testing.T) {
	long := strings.Repeat("abcd", 100)
	text := header +
		`{"type":"message","id":"u","parentId":"s","timestamp":"2026-01-01T10:00:00Z","message":{"role":"user","content":"do it"}}` + "\n" +
		answer("a1", "u", `"input":110,"output":10`, call("c1", "src/db.ts:1-20")) +
		result("r1", "a1", "c1", long) +
		// Another way, which the session abandoned.
		answer("lost", "r1", `"input":9000,"output":9`, "") +
		answer("a2", "r1", `"input":20,"cacheRead":200,"output":10`, call("c2", "src/db.ts")) +
		result("r2", "a2", "c2", long) +
		answer("a3", "r2", `"input":330,"output":10`, "") +
		`{"type":"compaction","id":"k","parentId":"a3","timestamp":"2026-01-01T11:00:00Z","tokensBefore":340,"tokensAfter":150,"firstKeptEntryId":"a3"}` + "\n" +
		answer("a4", "k", `"input":150,"output":10`, call("c3", "src/db.ts")) +
		result("r3", "a4", "c3", long) +
		answer("a5", "r3", `"input":260,"output":10`, "") +
		`{"type":"message","id":"half","par`
	r, err := Measure(strings.NewReader(text), []string{"src/db.ts", "src/other.ts"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Responses != 5 || r.Requests != 1 || r.Window != (Window{Peak: 330, Average: 214, Last: 260, Fixed: 100}) {
		t.Errorf("window: %+v, %d responses", r.Window, r.Responses)
	}
	if r.Sent.Tokens != 1070 || r.Sent.Cached != 200 {
		t.Errorf("sent: %+v", r.Sent)
	}
	// Each reading made the prompt grow 100 tokens. The first one was sent twice before the
	// compaction, the second and the third once.
	i := slices.IndexFunc(r.Sources, func(s Source) bool { return s.Name == "tool read" })
	if i < 0 || r.Sources[i] != (Source{"tool read", 3, 300, 400}) {
		t.Errorf("sources: %+v", r.Sources)
	}
	if r.Repeated != (Repeated{1, 100}) || r.Forgotten != (Repeated{1, 100}) || r.Compactions[0].Again != 1 {
		t.Errorf("repeated %+v, forgotten %+v, %+v", r.Repeated, r.Forgotten, r.Compactions)
	}
	if len(r.Files) != 1 || r.Files[0].Path != "src/db.ts" || r.Files[0].Compactions != 0 {
		t.Errorf("files: %+v", r.Files)
	}
	for _, bad := range []string{"", header, `{"type":"user","message":{"role":"user","content":"x"}}`, "not json"} {
		if _, err := Measure(strings.NewReader(bad), nil); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestWritingCommands(t *testing.T) {
	for text, want := range map[string]bool{
		"cat > src/a.ts <<'EOF'":                    true,
		"echo x >> notes.md":                        true,
		"sed -i 's/a/b/' src/a.ts":                  true,
		"git -C /app mv a b":                        true,
		"cd /app && rm -rf old":                     true,
		"npm run format":                            true,
		"python3 -c \"open('a.ts','w').write('')\"": true,
		"writeFileSync('a.ts', text)":               true,
		"await tool.edit({input})":                  true,
		"rg x src 2>/dev/null | head":               false,
		"npm test > /tmp/out.txt 2>&1":              false,
		"git diff HEAD && git log -p":               false,
		"items.filter((x) => x.size > 3)":           false,
		"node -e 'open(\"a.ts\")'":                  false,
		"npm run format:check":                      false,
	} {
		if writes(text) != want {
			t.Errorf("%s: want %v", text, want)
		}
	}
}

func TestRequests(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	write := func(name, text string) {
		file := filepath.Join(home, name)
		os.MkdirAll(filepath.Dir(file), 0o755)
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	claude := func(day, extra, role, content string) string {
		return `{"type":"` + role + `","cwd":"/app","timestamp":"2026-01-0` + day + `T10:00:00Z"` + extra + `,"message":{"role":"` + role + `","model":"opus","content":` + content + `}}` + "\n"
	}
	write(".claude/projects/-app/aaaa.jsonl", `{"type":"mode","timestamp":7}`+"\n"+
		claude("1", "", "user", `"copy the colors <system-reminder>secret</system-reminder>"`)+
		claude("1", "", "user", `[{"type":"tool_result","content":"ok"}]`)+
		claude("1", `,"isMeta":true`, "user", `"injected"`)+
		claude("1", `,"isCompactSummary":true`, "user", `"This session is being continued"`)+
		claude("1", "", "assistant", `[{"type":"text","text":"They are here.\n\nMay I replace **them**?"}]`))
	write(".omp/agent/sessions/x/2026_bbbb.jsonl", strings.ReplaceAll(header, "/app", "/app/web")+
		`{"type":"message","timestamp":"2026-01-02T10:00:00Z","message":{"role":"user","content":[{"type":"text","text":"analise. NAO execute mudanças"}]}}`+"\n"+
		`{"type":"message","timestamp":"2026-01-02T10:00:00Z","message":{"role":"assistant","model":"gpt","content":[{"type":"toolCall","name":"edit","arguments":{"input":"@@:open src/a.ts\n@@:find\nx"}},{"type":"toolCall","name":"write","arguments":{"path":"local://plan.md"}},{"type":"toolCall","name":"bash","arguments":{"command":"git add . && git -C /app commit -m x"}},{"type":"text","text":"Done."}]}}`+"\n")
	write(".omp/agent/sessions/y/2026_cccc.jsonl", strings.ReplaceAll(header, "/app", "/app-other")+
		`{"type":"message","timestamp":"2026-01-02T10:00:00Z","message":{"role":"user","content":"of another project"}}`+"\n")

	// A retired agent's logs can have the same format and project directory.
	write(".ciel/agent/sessions/x/2026_zzzz.jsonl", header+
		`{"type":"message","timestamp":"2026-01-03T10:00:00Z","message":{"role":"user","content":"old request"}}`+"\n")

	got, err := Requests("/app")
	if err != nil || len(got) != 2 {
		t.Fatalf("%v: %+v", err, got)
	}
	if a := got[0]; a.Agent != "claude" || a.Text != "copy the colors" || a.Open != "May I replace **them**?" || a.Compactions != 1 || a.Disobeyed {
		t.Errorf("claude: %+v", a)
	}
	if b := got[1]; b.Agent != "omp" || b.Session != "bbbb" || !b.Disobeyed || !slices.Equal(b.Changed, []string{"src/a.ts"}) || b.Commits != 1 || b.Open != "" {
		t.Errorf("omp: %+v", b)
	}

	if o, err := Find("", "/app"); err != nil || filepath.Base(o.File) != "2026_bbbb.jsonl" {
		t.Errorf("most recent of the folder: %+v %v", o, err)
	}
	if o, err := Find("ccc", "/app"); err != nil || filepath.Base(o.File) != "2026_cccc.jsonl" {
		t.Errorf("by identifier: %+v %v", o, err)
	}
	if _, err := Find("zzz", "/app"); err == nil {
		t.Error("discovered a retired agent's session by ID")
	}
}
