package guard

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/altvoratech/argos/internal/privatefile"
)

const logRules = "version = 1\n[guard.log]\nenabled = true\n"

func TestLogFollowsSessionProjectNotToolTarget(t *testing.T) {
	root := skillProject(t, logRules)
	other := skillProject(t, logRules)
	store := Store{Dir: t.TempDir()}
	e := Event{Name: "PreToolUse", Adapter: "omp", Session: "one", Audit: true, Cwd: filepath.Join(root, "src"), Tool: "read"}
	e.Input, _ = json.Marshal(map[string]string{"path": filepath.Join(other, "private", ".env")})
	expectGuard(t, store, e, "secret")
	e.Adapter = "pi"
	expectGuard(t, store, e, "secret")
	e.Adapter = "omp"
	skillFile(t, root, "argos.toml", "version = 1\n[guard.log]\nenabled = false\n")
	expectGuard(t, store, e, "secret")
	if _, err := os.Stat(filepath.Join(other, ".argos")); !os.IsNotExist(err) {
		t.Fatal("access to another project must not write there")
	}
	file := filepath.Join(root, ".argos/logs/omp/one.jsonl")
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !privatefile.Private(f, info) {
		t.Fatalf("expected private log: %v %v", info, err)
	}
	data, err := os.ReadFile(file)
	if err != nil || bytes.Contains(data, []byte("private")) || bytes.Contains(data, []byte(".env")) {
		t.Fatalf("expected metadata only: %s %v", data, err)
	}
	var call, policy logEntry
	lines := bytes.Split(data, []byte{'\n'})
	if len(lines) != 3 || len(lines[2]) != 0 || json.Unmarshal(lines[0], &call) != nil || json.Unmarshal(lines[1], &policy) != nil ||
		call.Event != "tool_call" || call.Call == "" || policy.Call != call.Call || policy.Decision != "deny" || len(policy.Rules) != 1 || policy.Rules[0] != "secret" {
		t.Fatalf("expected a single denial paired with its call: %s", data)
	}
}

func TestIsolatedAuditCorrelatesAgentsWithoutProviderIDs(t *testing.T) {
	root := skillProject(t, logRules)
	store := Store{Dir: t.TempDir()}
	for _, adapter := range []string{"antigravity", "opencode"} {
		e := Event{Adapter: adapter, Session: "private-session", Scope: "project", Audit: true, Cwd: root,
			Tool: "read", CallID: "private-call", Input: json.RawMessage(`{"path":"private-file"}`)}
		for _, actor := range []string{"private-parent", "private-child"} {
			e.Agent, e.Name = actor, "PreToolUse"
			expectGuard(t, store, e, "")
			e.Name = "PostToolUse"
			expectGuard(t, store, e, "")
		}
		files, err := filepath.Glob(filepath.Join(root, ".argos/logs", adapter, "*.jsonl"))
		if err != nil || len(files) != 1 {
			t.Fatalf("expected one %s audit file: %v %v", adapter, files, err)
		}
		data, err := os.ReadFile(files[0])
		if err != nil || bytes.Contains(data, []byte("private-")) || bytes.Contains([]byte(files[0]), []byte("private-session")) {
			t.Fatalf("unexpected audit data: %s %v", data, err)
		}
		var records [6]logEntry
		lines := bytes.Split(bytes.TrimSpace(data), []byte{'\n'})
		if len(lines) != len(records) {
			t.Fatalf("incomplete audit: %s", data)
		}
		for i, line := range lines {
			if err := json.Unmarshal(line, &records[i]); err != nil {
				t.Fatal(err)
			}
			entry, first := records[i], records[i-i%3]
			if entry.Actor == "" || entry.Scope != "project" || entry.Actor != first.Actor || entry.Call == "" || entry.Call != first.Call {
				t.Fatalf("lost correlation: %s", data)
			}
		}
		if records[0].Actor == records[3].Actor || records[0].Call == records[3].Call {
			t.Fatalf("merged actions across agents: %s", data)
		}
	}
}

func TestLogSessionTraversal(t *testing.T) {
	root := skillProject(t, logRules)
	store := Store{Dir: t.TempDir()}
	e := Event{Name: "SessionStart", Adapter: "omp", Session: "../../../victim", Audit: true, Cwd: root}
	start, err := Handle(t.Context(), store, e)
	if err != nil || start.Specific == nil || !start.Specific.LogError {
		t.Fatalf("invalid log destination must warn: %+v %v", start, err)
	}
	e.Name, e.Tool = "PreToolUse", "read"
	if _, err := Handle(t.Context(), store, e); err == nil {
		t.Fatal("an invalid session must still fail preflight")
	}
	if _, err := os.Stat(filepath.Join(root, "victim.jsonl")); !os.IsNotExist(err) {
		t.Fatal("log escaped its directory")
	}
}

func TestLogCannotRedirectOrChangePolicy(t *testing.T) {
	for _, kind := range []string{"parent link", "file link", "hard link", "bad ignore"} {
		t.Run(kind, func(t *testing.T) {
			root := skillProject(t, logRules)
			store := Store{Dir: t.TempDir()}
			victim := filepath.Join(root, "victim.jsonl")
			skillFile(t, root, "victim.jsonl", "untouched")
			dir := filepath.Join(root, ".argos/logs/omp")
			file := filepath.Join(dir, "one.jsonl")
			if kind != "parent link" {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			e := Event{Name: "PreToolUse", Adapter: "omp", Session: "one", Audit: true, Cwd: root, Tool: "read"}
			var err error
			switch kind {
			case "parent link":
				// A junction needs no privilege on Windows.
				if link := filepath.Join(root, ".argos"); runtime.GOOS == "windows" {
					err = exec.Command("cmd", "/d", "/c", "mklink", "/J", link, root).Run()
				} else {
					err = os.Symlink(root, link)
				}
			case "file link":
				if runtime.GOOS == "windows" {
					t.Skip("a file symlink needs a privilege on Windows")
				}
				err = os.Symlink(victim, file)
			case "hard link":
				err = os.Link(victim, file)
			case "bad ignore":
				skillFile(t, dir, ".gitignore", "!*.jsonl\n")
			}
			if err != nil {
				t.Fatal(err)
			}
			for path, want := range map[string]string{"file.txt": "", ".env": "deny"} {
				e.Input, _ = json.Marshal(map[string]string{"path": path})
				answer, err := Handle(t.Context(), store, e)
				if err != nil || answer.Specific == nil || !answer.Specific.LogError || answer.Specific.Decision != want {
					t.Fatalf("log failure must warn without changing %q: %+v %v", want, answer.Specific, err)
				}
			}
			if data, err := os.ReadFile(victim); err != nil || string(data) != "untouched" {
				t.Fatalf("changed another file: %s %v", data, err)
			}
		})
	}
}
