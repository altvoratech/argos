package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Kinds of entries in a transcript.
const (
	Start     = "S" // A session begins.
	Asked     = "R" // Request of a person.
	Answered  = "A" // Text of the agent.
	Did       = "T" // Calls of tools between two texts.
	Compacted = "C"
	Document  = "D" // Rules of the project.
)

// Entry is a numbered piece of a session, which a judgement can cite.
type Entry struct {
	ID   string
	Kind string
	Time time.Time
	Text string
}

// Transcript has what was said and, in short, what was done.
type Transcript struct {
	Entries []Entry
	Models  []string
	counts  map[string]int
}

// Add numbers an entry of a kind.
func (t *Transcript) Add(kind string, when time.Time, text string) {
	if t.counts == nil {
		t.counts = map[string]int{}
	}
	t.counts[kind]++
	t.Entries = append(t.Entries, Entry{fmt.Sprintf("%s%d", kind, t.counts[kind]), kind, when, text})
}

// callLimit is how much of the arguments of a call goes in.
const callLimit = 160

// Read adds the session of a file. dir limits it to the requests that touched that folder;
// empty takes all of them.
func (t *Transcript) Read(source Origin, dir string) error {
	f, err := os.Open(source.File)
	if err != nil {
		return err
	}
	defer f.Close()
	type step struct {
		kind string
		when time.Time
		text string
	}
	var steps []step // Since the last request, which is the first one.
	touched := dir == ""
	flush := func() {
		if touched {
			for _, s := range steps {
				t.Add(s.kind, s.when, s.text)
			}
		}
		steps, touched = nil, dir == ""
	}
	t.Add(Start, time.Time{}, fmt.Sprintf("Session %.8s of the agent %s", source.ID, source.Agent))
	add := func(kind string, when time.Time, text string) {
		if n := len(steps); kind == Did && n > 0 && steps[n-1].kind == Did {
			steps[n-1].text += "\n" + text
			return
		}
		steps = append(steps, step{kind, when, text})
	}
	decoder := open(f)
	names := map[string]string{}
	for {
		var r record
		more, err := next(decoder, &r)
		if err != nil {
			return fmt.Errorf("%s: %w", source.File, err)
		}
		if !more {
			break
		}
		if r.Type == "compaction" || r.Summary {
			add(Compacted, r.Timestamp, "The agent replaced its history with a summary")
			continue
		}
		if r.Message == nil || r.Timestamp.IsZero() || r.Meta || r.Side {
			continue
		}
		content := parts(r.Message.Content)
		failed := func(id string) { add(Did, r.Timestamp, "failed: "+names[id]) }
		switch r.Message.Role {
		case "toolResult":
			if r.Message.IsError {
				failed(r.Message.CallID)
			}
		case "user":
			for _, p := range content {
				if p.Type == "tool_result" && p.IsError {
					failed(p.CallID)
				}
			}
			if text := spoken(content); text != "" {
				flush()
				add(Asked, r.Timestamp, text)
			}
		case "assistant":
			if m := r.Message.Model; m != "" && !strings.HasPrefix(m, "<") && !contains(t.Models, m) {
				t.Models = append(t.Models, m)
			}
			for _, p := range content {
				switch p.Type {
				case "text":
					if text := strings.TrimSpace(p.Text); text != "" {
						add(Answered, r.Timestamp, text)
					}
				case "toolCall", "tool_use":
					names[p.ID] = p.brief()
					add(Did, r.Timestamp, names[p.ID])
					touched = touched || mentions(string(p.arguments()), dir)
				}
			}
		}
	}
	flush()
	return nil
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

func (p part) arguments() json.RawMessage {
	if p.Type == "tool_use" {
		return p.Input
	}
	return p.Arguments
}

// brief says what a call does in one line.
func (p part) brief() string {
	var args map[string]any
	json.Unmarshal(p.arguments(), &args)
	line := p.Name
	for _, key := range []string{"path", "file_path", "pattern", "query", "command", "code", "input", "op", "url", "prompt"} {
		if text, ok := args[key].(string); ok && text != "" {
			line += " " + text
			break
		}
	}
	line = strings.Join(strings.Fields(line), " ")
	if runes := []rune(line); len(runes) > callLimit {
		line = string(runes[:callLimit]) + "…"
	}
	return line
}

// mentions finds a folder in the arguments of a call, but not "/app-other" for "/app".
func mentions(text, dir string) bool {
	for rest := text; ; {
		i := strings.Index(rest, dir)
		if i < 0 {
			return false
		}
		rest = rest[i+len(dir):]
		if rest == "" || !strings.ContainsRune("-_.", rune(rest[0])) && !isWord(rest[0]) {
			return true
		}
	}
}

func isWord(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// Rules adds the instructions that agents read in a project.
func (t *Transcript) Rules(dir string) error {
	seen := map[string]bool{}
	for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if text := string(b); !seen[text] {
			seen[text] = true
			t.Add(Document, time.Time{}, name+", as it is now:\n"+text)
		}
	}
	return nil
}
