// Package session measures how a coding agent used its context window, from the JSONL file
// that Oh My Pi, Pi and Ciel keep of each session.
package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"
)

type entry struct {
	Type      string    `json:"type"`
	ID        string    `json:"id"`
	Parent    string    `json:"parentId"`
	Timestamp time.Time `json:"timestamp"`

	// session
	Dir string `json:"cwd"`
	// message
	Message *message `json:"message"`
	// custom_message
	Content json.RawMessage `json:"content"`
	// compaction
	Before    int    `json:"tokensBefore"`
	After     int    `json:"tokensAfter"`
	FirstKept string `json:"firstKeptEntryId"`
	// model_usage
	Purpose string `json:"purpose"`
	Usage   *usage `json:"usage"`
}

type message struct {
	Role     string          `json:"role"`
	Content  json.RawMessage `json:"content"`
	Model    string          `json:"model"`
	Usage    *usage          `json:"usage"`
	Wait     float64         `json:"ttft"`
	Snapshot struct {
		Fixed int `json:"nonMessageTokens"`
	} `json:"contextSnapshot"`

	CallID   string `json:"toolCallId"`
	ToolName string `json:"toolName"`
	IsError  bool   `json:"isError"`
	// Steering is a message sent while the agent was working on the previous one.
	Steering bool `json:"steering"`
}

type usage struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	CacheRead  int `json:"cacheRead"`
	CacheWrite int `json:"cacheWrite"`
	Cost       struct {
		Total float64 `json:"total"`
	} `json:"cost"`
}

func (u usage) prompt() int { return u.Input + u.CacheRead + u.CacheWrite }

type part struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
	Input     json.RawMessage `json:"input"` // The same, in Claude Code.
	// Results are inside of messages in Claude Code.
	CallID  string `json:"tool_use_id"`
	IsError bool   `json:"is_error"`
}

// parts accepts plain text too.
func parts(raw json.RawMessage) []part {
	var list []part
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return []part{{Type: "text", Text: text}}
	}
	return nil
}

var errNotSession = errors.New("this is not a session of Oh My Pi, Pi or Ciel")

// lines reads a session, which has one record per line.
type lines struct {
	*bufio.Reader
	// damaged counts the lines that are not JSON, as when the computer stopped while writing.
	damaged int
}

func open(input io.Reader) *lines { return &lines{Reader: bufio.NewReaderSize(input, 1<<20)} }

// next decodes one record. It skips damaged lines and records with another shape, which belong
// to extensions and to parts of the agent that do not matter here. False is the end of the
// file, also when the last record is incomplete, because the session may still be running.
func next[T any](input *lines, record *T) (bool, error) {
	for {
		line, err := input.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		last := err != nil
		if line = bytes.TrimSpace(line); len(line) > 0 {
			var empty T
			*record = empty
			var shape *json.UnmarshalTypeError
			switch err := json.Unmarshal(line, record); {
			case err == nil:
				return true, nil
			case errors.As(err, &shape), last:
			default:
				input.damaged++
			}
		}
		if last {
			return false, nil
		}
	}
}

func read(input io.Reader) ([]entry, error) {
	decoder := open(input)
	var entries []entry
	for {
		var e entry
		more, err := next(decoder, &e)
		if err != nil {
			return nil, fmt.Errorf("after record %d of the session: %w", len(entries), err)
		}
		if !more {
			break
		}
		entries = append(entries, e)
	}
	if !slices.ContainsFunc(entries, func(e entry) bool { return e.Type == "session" }) {
		return nil, errNotSession
	}
	return entries, nil
}

// active follows the parents from the last message: a session can go back and take another
// way, and what was left behind is not in the window.
func active(entries []entry) []entry {
	index := make(map[string]int, len(entries))
	last := -1
	for i, e := range entries {
		if e.ID != "" {
			index[e.ID] = i
		}
		if e.Type == "message" || e.Type == "compaction" || e.Type == "custom_message" {
			last = i
		}
	}
	var way []entry
	for i, ok := last, last >= 0; ok; i, ok = index[entries[i].Parent] {
		way = append(way, entries[i])
		// A parent always comes before.
		if p, found := index[entries[i].Parent]; !found || p >= i {
			break
		}
	}
	slices.Reverse(way)
	return way
}

// within includes the folders of a project: an agent may have started in one of them.
func within(where, dir string) bool {
	rel, err := filepath.Rel(dir, where)
	return err == nil && filepath.IsLocal(rel)
}

// Folder is where the session ran. It reads only the first records: a header or, in Claude
// Code, the first message.
func Folder(file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	decoder := open(f)
	for range 50 {
		var e entry
		if more, err := next(decoder, &e); !more {
			if err != nil {
				return "", err
			}
			break
		}
		if e.Dir != "" {
			return e.Dir, nil
		}
	}
	return "", errNotSession
}
