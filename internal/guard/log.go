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
	"golang.org/x/sys/unix"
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

// Walk relative to open directories. A checkout may contain symlinks, hard
// links or FIFOs. Do not follow them, block on them or change their modes.
func appendLog(root, adapter, session string, data []byte) error {
	dir, err := unix.Open(root, unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer func() { unix.Close(dir) }()
	for _, part := range []string{".argos", "logs", adapter} {
		if err := unix.Mkdirat(dir, part, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		next, err := unix.Openat(dir, part, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
		if err != nil {
			return err
		}
		unix.Close(dir)
		dir = next
	}
	if err := ignoreLogs(dir); err != nil {
		return err
	}
	f, err := logFile(dir, session+".jsonl", unix.O_WRONLY|unix.O_CREAT|unix.O_APPEND)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

func logFile(dir int, name string, flags int) (*os.File, error) {
	fd, err := unix.Openat(dir, name, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Mode&0o077 != 0 || int(st.Uid) != os.Geteuid() {
		unix.Close(fd)
		return nil, fs.ErrPermission
	}
	return os.NewFile(uintptr(fd), name), nil
}

func ignoreLogs(dir int) error {
	const ignore = "*\n"
	f, err := logFile(dir, ".gitignore", unix.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		f, err = logFile(dir, ".gitignore", unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY)
		if err == nil {
			_, err = f.WriteString(ignore)
			return errors.Join(err, f.Close())
		}
		if errors.Is(err, fs.ErrExist) {
			f, err = logFile(dir, ".gitignore", unix.O_RDONLY)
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
