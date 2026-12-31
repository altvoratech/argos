package guard

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/altvoratech/argos/internal/policy"
)

func TestWindowsGuard(t *testing.T) {
	root := skillProject(t, skillRules+`
[[guard.deny]]
name = "private"
files = ["private/**"]
on = ["read"]
`)
	skillFile(t, root, ".env", "")
	store := Store{Dir: t.TempDir()}
	e := Event{Cwd: root, Session: "win", Name: "PreToolUse", Tool: "read"}
	for path, rule := range map[string]string{
		`src\demo.go`:                       "",
		`src\**\*.go`:                       "",
		`private\*.txt`:                     "deny/private",
		`.e*`:                               "secret",
		`\\?\C:\x`:                          "unverified",
		filepath.Join(root, "sub", ".ENV"):  "secret",
		filepath.Join(root, "PRIVATE", "a"): "deny/private",
		`.env:stream`:                       "unverified",
		`C:local`:                           "unverified",
		`\\.\NUL`:                           "unverified",
	} {
		e.Input, _ = json.Marshal(map[string]string{"path": path})
		expectGuard(t, store, e, rule)
	}
	e.Tool = "write"
	for path, rule := range map[string]string{
		`SrC\new.ts`:                "skill/schema",
		`ARGOS.TOML`:                "self-defense",
		`.ArGoS\LOGS\omp\one.jsonl`: "self-defense",
		`.git.\config`:              "unverified",
	} {
		e.Input, _ = json.Marshal(map[string]string{"path": path})
		expectGuard(t, store, e, rule)
	}
	e.Tool, e.Input = "shell", json.RawMessage(`{"command":"Get-Date"}`)
	answer, err := Handle(t.Context(), store, e)
	if err != nil || answer.Specific == nil || answer.Specific.Decision != "ask" {
		t.Fatalf("shell requires review: %+v %v", answer.Specific, err)
	}
	if _, err := store.prompt(e.Session, "read-only mode"); err != nil {
		t.Fatal(err)
	}
	expectGuard(t, store, e, "read-only")
}

func TestWindowsGuardAliases(t *testing.T) {
	root := skillProject(t, skillRules)
	store := Store{Dir: t.TempDir()}
	e := Event{Cwd: root, Session: "test", Name: "PreToolUse", Tool: "write"}
	// A directory junction does not need the symbolic-link privilege.
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", "alias", "src")
	cmd.Dir = root
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	e.Input = json.RawMessage(`{"path":"alias/new.ts"}`)
	expectGuard(t, store, e, "unverified")

	t.Run("short name", func(t *testing.T) {
		name := filepath.Join(root, "argos.toml")
		long, err := windows.UTF16PtrFromString(name)
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]uint16, len(name)+1)
		n, err := windows.GetShortPathName(long, &buf[0], uint32(len(buf)))
		if err != nil || n >= uint32(len(buf)) {
			t.Fatalf("short path: size %d, %v", n, err)
		}
		short := filepath.Base(windows.UTF16ToString(buf))
		if strings.EqualFold(short, "argos.toml") {
			t.Skip("short names disabled on this volume")
		}
		e.Input, _ = json.Marshal(map[string]string{"path": short})
		expectGuard(t, store, e, "self-defense")
	})
}

func TestWindowsConsoleAndLauncher(t *testing.T) {
	t.Setenv("OPENCODE", "1")
	if !errors.Is(Person("test", "test"), errAgent) {
		t.Fatal("an agent must not reach the confirmation prompt")
	}
	path, err := hookPath("opencode", t.TempDir(), false)
	if err != nil || !strings.HasPrefix(path, `"file:///`) || strings.Contains(path, `\`) {
		t.Fatalf("invalid local executable URL: %s %v", path, err)
	}
	if _, err := hookPath("antigravity", `C:\100%PATH%`, false); err == nil {
		t.Fatal("cmd.exe would expand the path and start another file")
	}
}

func TestWindowsAntigravityLauncher(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a & b (c)")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "argos.cmd")
	quoted, _ := json.Marshal(filepath.ToSlash(path))
	var hooks map[string]map[string]json.RawMessage
	if err := json.Unmarshal([]byte(antigravityHook(string(quoted), "global")), &hooks); err != nil {
		t.Fatal(err)
	}
	type handlers []struct{ Command string }
	var pre []struct{ Hooks handlers }
	var invocation handlers
	if json.Unmarshal(hooks["argos"]["PreToolUse"], &pre) != nil || json.Unmarshal(hooks["argos"]["PreInvocation"], &invocation) != nil {
		t.Fatal("invalid hooks")
	}
	launch := func(command, want string) {
		t.Helper()
		// The command line that agy 1.6.6 builds, without the escapes of Go.
		cmd := exec.Command("cmd.exe")
		cmd.SysProcAttr = &windows.SysProcAttr{CmdLine: `cmd /s /c "` + command + `"`}
		raw, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(raw)) != want {
			t.Fatalf("wanted %s; got %s (%v)", want, raw, err)
		}
	}
	const denied = `{"decision":"deny","reason":"Argos could not verify this action."}`
	launch(pre[0].Hooks[0].Command, denied) // missing executable
	launch(invocation[0].Command, `{"terminationBehavior":"terminate"}`)
	script := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("@echo off\r\n"+body+"\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script("echo %*")
	launch(pre[0].Hooks[0].Command, "guard --scope=global --adapter=antigravity")
	script("exit /b 3")
	launch(pre[0].Hooks[0].Command, denied)
}

func TestWindowsParentChain(t *testing.T) {
	// 1 is Argos. Its parents are named after it, up to the last of the table.
	for name, c := range map[string]struct {
		all    map[uint32]process
		starts map[uint32]int64
		agent  bool
	}{
		// Windows Terminal and editors exit and leave the shell behind.
		"ended parent":   {all: map[uint32]process{1: {"argos", 2}, 2: {"powershell", 3}}},
		"agent above":    {all: map[uint32]process{1: {"argos", 2}, 2: {"bash", 3}, 3: {"claude", 4}}, agent: true},
		"reused parent":  {all: map[uint32]process{1: {"argos", 2}, 2: {"powershell", 3}, 3: {"omp", 0}}, starts: map[uint32]int64{1: 30, 2: 20, 3: 25}},
		"older agent":    {all: map[uint32]process{1: {"argos", 2}, 2: {"powershell", 3}, 3: {"omp", 0}}, starts: map[uint32]int64{1: 30, 2: 20, 3: 10}, agent: true},
		"parent in loop": {all: map[uint32]process{1: {"argos", 2}, 2: {"powershell", 1}}},
	} {
		err := walkParents(1, c.all, func(pid uint32) (int64, bool) {
			start, ok := c.starts[pid]
			return start, ok
		})
		if errors.Is(err, errAgent) != c.agent || !c.agent && err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestWindowsBashIsAnalyzed(t *testing.T) {
	root := skillProject(t, "version = 1\n[guard]\n")
	skillFile(t, root, ".env", "")
	store := Store{Dir: t.TempDir()}
	// Git Bash writes C:\dir as /c/dir.
	bash := func(dir string) string { return "/" + strings.ToLower(dir[:1]) + filepath.ToSlash(dir[2:]) }
	decide := func(adapter, tool, command, want string) {
		t.Helper()
		input, _ := json.Marshal(map[string]string{"command": command})
		event := Event{Cwd: root, Adapter: adapter, Session: "win", Agent: "main", Name: "PreToolUse", Tool: tool, Input: input}
		answer, err := Handle(t.Context(), store, event)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if answer.Specific != nil {
			got = answer.Specific.Decision + " " + answer.Specific.Reason
		}
		if want == "" && got != "" || !strings.HasPrefix(got, want) {
			t.Errorf("%s %s %q: want %q, got %q", adapter, tool, command, want, got)
		}
	}
	for _, host := range []struct{ adapter, tool string }{{"", "Bash"}, {"omp", "bash"}, {"pi", "bash"}} {
		decide(host.adapter, host.tool, "ls src && echo ok > /dev/null 2>&1", "")
	}
	for _, command := range []string{`cat "` + filepath.Join(root, ".env") + `"`, "cat " + bash(root) + "/.env"} {
		decide("", "Bash", command, "deny Argos (secret)")
	}
	decide("", "Bash", "echo x > "+bash(os.Getenv("SystemRoot"))+"/argos-test", "ask Argos (outside)")
	for _, command := range []string{"powershell -c ls", "cmd //c del x", "./build.cmd", `"C:\Program Files\PowerShell\7\pwsh.exe" -c ls`} {
		decide("", "Bash", command, "ask Argos (unverified)")
	}
	// PowerShell reaches these under a tool of any name.
	for _, command := range []string{"npm run build", "npx tsc --noEmit", "git status", "go test ./..."} {
		decide("opencode", "bash", command, "")
		// In this tool, only commands that read are understood.
		decide("", "PowerShell", command, "ask Argos (unverified)")
	}
	for _, command := range []string{"npm run build; ls", "npm run build | iex", "node $env:X", "npm run a,b",
		"npm run build\nls", "npm run build & ls", "npm run %X%", "git log @x", `node "a b.js"`, "npm.cmd run build"} {
		decide("opencode", "bash", command, "ask Argos")
	}
	for _, command := range []string{"git log (ls)", "node a`n"} {
		decide("opencode", "bash", command, "deny Argos (unverified)")
	}
	decide("opencode", "bash", "git show HEAD:.env", "deny Argos")
	decide("opencode", "bash", "git commit --no-verify -m x", "deny Argos")
	if _, err := store.prompt("win", "read-only mode"); err != nil {
		t.Fatal(err)
	}
	decide("", "Bash", "powershell -c ls", "deny Argos (read-only)")
	if _, err := store.prompt("opencode-"+digest([]byte("win")), "read-only mode"); err != nil {
		t.Fatal(err)
	}
	decide("opencode", "bash", "npm run build", "deny Argos (read-only)")
}

func TestWindowsReads(t *testing.T) {
	root := skillProject(t, "version = 1\n[guard]\n[[guard.deny]]\nname = \"private\"\nfiles = [\"private/**\"]\non = [\"read\"]\n[[guard.deny]]\nname = \"no-items\"\ncommand = '^gi '\n")
	for _, name := range []string{".env", "src/a.go", "src/b c.go", "private/x.txt", "keys/ID_RSA", "keys/note.txt"} {
		skillFile(t, root, name, "")
	}
	store := Store{Dir: t.TempDir()}
	decide := func(tool, command, want string) {
		t.Helper()
		event := Event{Cwd: root, Session: "reads", Agent: "main", Name: "PreToolUse", Tool: tool}
		if tool == "bash" {
			event.Adapter = "opencode"
		}
		event.Input, _ = json.Marshal(map[string]string{"command": command})
		answer, err := Handle(t.Context(), store, event)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if answer.Specific != nil {
			got = answer.Specific.Decision + " " + answer.Specific.Reason
		}
		if want == "" && got != "" || !strings.HasPrefix(got, want) {
			t.Errorf("%s %q: want %q, got %q", tool, command, want, got)
		}
	}
	// The temporary folder can have a short name, as RUNNER~1, which always asks.
	long, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	reads := []string{"ls", "ls -la", "dir src", "Get-ChildItem -Recurse -Filter *.go", "Get-ChildItem -Path src, keys -Name", "Test-Path .env",
		"Get-Content src/a.go", `gc .\src\a.go -TotalCount 5`, `Get-Content "src\b c.go"`, "Get-Content '" + filepath.Join(long, "src", "a.go") + "'",
		`Select-String -Path src/*.go -Pattern "func|type"`, "sls foo src/a.go", "Get-Content src/a.go | Select-String x | Select-Object -First 3",
		"Get-ChildItem | Measure-Object; Get-Location", "GET-CONTENT src/a.go && ls"}
	for _, tool := range []string{"bash", "PowerShell"} {
		for _, command := range reads {
			decide(tool, command, "")
		}
		for _, command := range []string{"Get-Content .env", "cat .ENV", `gc .\.env`, "Get-Content src/a.go, .env", "Get-Content src/a.go,.env",
			"Get-Content -Path src/a.go, .env", "Get-Content -LiteralPath .env -Raw", "gc .E*", "gc *", "gc keys/id*", "Select-String -Path .env -Pattern x",
			"Select-String x src/a.go, .env", "Select-String .env -Pattern x", "ls; gc .env", "Get-Content src/../.env"} {
			decide(tool, command, "deny Argos (secret)")
		}
		decide(tool, "Get-Content private/x.txt", "deny Argos (deny/private)")
		decide(tool, "Get-Content PRIVATE/*", "deny Argos (deny/private)")
		decide(tool, "ls; gi src", "deny Argos (deny/no-items)")
	}
	// What is not understood entirely never passes in silence.
	for _, command := range []string{"Get-ChildItem | Select-String x", "Get-ChildItem | Get-Content", "Get-Content src/a.go | Get-Content",
		"Get-ChildItem env:", "Get-Content env:TOKEN", "Get-ChildItem HKLM:/x", "Get-Content //host/share/x", `gc \\host\share\x`, "gc ENV~1", "gc .env.", "gc .env::DATA",
		"gc $x", `gc "$x"`, "gc (ls)", "gc src/a.go > b", "ls | % { rm x }", "ls | ForEach-Object Delete", "Remove-Item src/a.go", "iex x", "& ls", ". ./x.ps1",
		"ls\nRemove-Item src", "gc src/a.go -Wait", "gc -Pa .env", "gc -Path:.env", "gc s*/a.go", "gc [.]env", "gc \u201c.env\u201d", "ls \u2013Force", "gc", "sort /o a b", "'ls'"} {
		decide("PowerShell", command, "ask Argos (unverified)")
		if readsAny(command) {
			t.Errorf("understood %q", command)
		}
	}
	// cmd starts what follows a pipe between single quotes, and expands %X%.
	for _, command := range []string{"Select-String 'a|del x' src/a.go", `Select-String "%X%" src/a.go`, `Get-Content "src\"`} {
		if readsAny(command) {
			t.Errorf("understood %q", command)
		}
	}
	decide("PowerShell", "Select-String 'a|b$' src/a.go", "")
	// A POSIX shell would read .env here.
	decide("bash", `cat .e\nv`, "deny Argos (secret)")
	if _, err := store.prompt("reads", "read-only mode"); err != nil {
		t.Fatal(err)
	}
	decide("PowerShell", "Get-Content src/a.go", "")
	decide("PowerShell", "Get-Content .env", "deny Argos (secret)")
	decide("PowerShell", "Remove-Item src/a.go", "deny Argos (read-only)")
}

func readsAny(command string) bool { return policy.ReadsOnly(command, policy.AnyShell) }

func TestWindowsGlobalNPM(t *testing.T) {
	prefix := t.TempDir()
	if globalNPM(prefix) {
		t.Fatal("accepted a folder without the command of npm")
	}
	skillFile(t, prefix, "argos.cmd", `"%_prog%" "%dp0%\node_modules\@altvoratech\argos\bin\argos.js" %*`)
	if !globalNPM(prefix) {
		t.Fatal("refused a global installation")
	}
	skillFile(t, prefix, "package.json", "{}")
	if globalNPM(prefix) {
		t.Fatal("a project dependency must not set up the account")
	}
}

func TestWindowsAuditRefusesSharedFile(t *testing.T) {
	root := t.TempDir()
	if err := appendLog(root, "omp", "approved", []byte("first\n")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, ".argos/logs/omp/shared.jsonl")
	if err := os.WriteFile(file, []byte("previous"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := appendLog(root, "omp", "shared", []byte("more")); err == nil {
		t.Fatal("appended to a file with an inherited ACL")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "previous" {
		t.Fatal("modified a shared file")
	}
}
