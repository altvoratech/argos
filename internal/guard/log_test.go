package guard

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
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
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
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
				err = os.Symlink(root, filepath.Join(root, ".argos"))
			case "file link":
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
