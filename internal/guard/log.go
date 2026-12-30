package guard

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/policy"
)

// One hook invocation, not a session cache. The policy and logger see the
// same configuration, even if a tool operates on a different checkout.
type sessionLog struct {
	root  string
	guard *config.Guard
	err   error
	rules []string
}

func openLog(e Event) sessionLog {
	if !e.Audit || e.Adapter != "omp" && !e.isolated() || !filepath.IsAbs(e.Cwd) || e.Name == "Stop" {
		return sessionLog{}
	}
	root, err := policy.GitRoot(e.Cwd)
	if err != nil || root == "" {
		return sessionLog{}
	}
	g, err := loadGuard(root)
	return sessionLog{root: root, guard: g, err: err}
}

func (l sessionLog) enabled() bool { return l.guard != nil && l.guard.Log.Enabled }

func (l sessionLog) settings(root string) (*config.Guard, error) {
	if l.root != "" && root == l.root {
		return l.guard, l.err
	}
	return loadGuard(root)
}

// Never serialize the hook input, message, command, path or provider call ID.
type logEntry struct {
	Time     time.Time `json:"time"`
	Event    string    `json:"event"`
	Tool     string    `json:"tool,omitempty"`
	Actor    string    `json:"actor,omitempty"`
	Scope    string    `json:"scope,omitempty"`
	Call     string    `json:"call,omitempty"`
	Decision string    `json:"decision,omitempty"`
	Rules    []string  `json:"rules,omitempty"`
	Result   string    `json:"result,omitempty"`
}

func (l sessionLog) record(e Event, answer *Answer, failure error) {
	entry := logEntry{Time: time.Now().UTC()}
	if e.isolated() {
		entry.Actor = e.actor()
		entry.Scope = e.Scope
		if e.CallID != "" {
			// Match before/after notifications without storing a provider ID.
			e.CallID = digest([]byte(entry.Actor + "\x00" + e.CallID))[:24]
		}
	}
	var data []byte
	add := func() {
		line, _ := json.Marshal(entry)
		data = append(data, line...)
		data = append(data, '\n')
	}
	switch e.Name {
	case "SessionStart":
		entry.Event = "session_start"
		if e.Source == "compact" {
			entry.Event = "compaction"
		}
	case "SessionEnd":
		entry.Event = "session_end"
	case "UserPromptSubmit":
		entry.Event = "prompt"
	case "PreToolUse":
		entry.Event = "tool_call"
		if e.isolated() && e.CallID != "" {
			entry.Call = e.CallID
		} else {
			entry.Call = rand.Text()
		}
		if identifier.MatchString(e.Tool) {
			entry.Tool = e.Tool
		}
		add()
		entry.Event, entry.Rules, entry.Decision = "policy", l.rules, "allow"
		if failure != nil {
			entry.Decision = "ask"
			if e.isolated() {
				entry.Decision = "deny"
			}
		} else if answer.Specific != nil {
			entry.Decision = answer.Specific.Decision
		}
		if !e.isolated() {
			if answer.Specific == nil {
				answer.Specific = &Specific{Event: e.Name}
			}
			answer.Specific.LogCall = entry.Call
		}
	case "ArgosApproval", "PostToolUse":
		if !identifier.MatchString(e.CallID) {
			return
		}
		entry.Call = e.CallID
		if e.Name == "ArgosApproval" {
			if !slices.Contains([]string{"approved_once", "approved_session", "reused", "refused", "cancelled", "no_ui"}, e.Choice) {
				return
			}
			entry.Event, entry.Decision = "approval", e.Choice
		} else {
			entry.Event, entry.Result = "tool_result", "ok"
			if e.Failed {
				entry.Result = "error"
			}
		}
	default:
		return
	}
	add()
	if !identifier.MatchString(e.Session) || e.Session[0] == '.' || appendLog(l.root, e.Adapter, e.Session, data) != nil {
		if answer.Specific == nil {
			answer.Specific = &Specific{Event: e.Name}
		}
		answer.Specific.LogError = true
	}
}

func appendLog(root, adapter, session string, data []byte) error {
	if !filepath.IsLocal(session + ".jsonl") {
		return fs.ErrPermission
	}
	dir, err := openLogDir(root, adapter)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := ignoreLogs(dir); err != nil {
		return err
	}
	f, err := logFile(dir, session+".jsonl", os.O_WRONLY|os.O_CREATE|os.O_APPEND)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

func ignoreLogs(dir *os.File) error {
	const ignore = "*\n"
	f, err := logFile(dir, ".gitignore", os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		f, err = logFile(dir, ".gitignore", os.O_CREATE|os.O_EXCL|os.O_WRONLY)
		if err == nil {
			_, err = f.WriteString(ignore)
			return errors.Join(err, f.Close())
		}
		if errors.Is(err, fs.ErrExist) {
			f, err = logFile(dir, ".gitignore", os.O_RDONLY)
		}
	}
	if err != nil {
		return err
	}
	defer f.Close()
	text, err := io.ReadAll(io.LimitReader(f, int64(len(ignore)+1)))
	if err != nil || string(text) != ignore {
		return fs.ErrPermission
	}
	return nil
}
