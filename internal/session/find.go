package session

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Origin is the file of a session.
type Origin struct {
	File, Agent, ID string
	Changed         time.Time
	// Away is set when the session started in another folder and only worked in this one.
	Away bool
}

var agents = []struct{ name, pattern string }{
	{"omp", ".omp/agent/sessions/*/*.jsonl"},
	{"pi", ".pi/agent/sessions/*/*.jsonl"},
	{"ciel", ".ciel/agent/sessions/*/*.jsonl"},
	{"claude", ".claude/projects/*/*.jsonl"},
}

func origins() ([]Origin, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	var all []Origin
	for _, agent := range agents {
		files, err := filepath.Glob(filepath.Join(home, agent.pattern))
		if err != nil {
			return nil, err
		}
		for _, file := range files {
			info, err := os.Stat(file)
			if err != nil {
				continue // Removed in the meantime.
			}
			// Most names are "<date>_<identifier>.jsonl", and those of Claude Code only have the
			// identifier.
			id := strings.TrimSuffix(filepath.Base(file), ".jsonl")
			if _, after, ok := strings.Cut(id, "_"); ok {
				id = after
			}
			all = append(all, Origin{File: file, Agent: agent.name, ID: id, Changed: info.ModTime()})
		}
	}
	slices.SortFunc(all, func(a, b Origin) int { return b.Changed.Compare(a.Changed) })
	return all, nil
}

// Find returns one session: a file, the one whose identifier starts with want or, without
// want, the most recent one that worked in dir.
func Find(want, dir string) (Origin, error) {
	if info, err := os.Stat(want); err == nil && !info.IsDir() {
		return Origin{File: want, Agent: "unknown", ID: strings.TrimSuffix(filepath.Base(want), ".jsonl"), Changed: info.ModTime()}, nil
	}
	if want == "" {
		found, err := Of(dir)
		if err != nil {
			return Origin{}, err
		}
		if len(found) == 0 {
			return Origin{}, fmt.Errorf("no session of %s. Give the file, or the start of its identifier", dir)
		}
		return found[0], nil
	}
	all, err := origins()
	if err != nil {
		return Origin{}, err
	}
	for _, o := range all {
		if strings.HasPrefix(o.ID, want) {
			return o, nil
		}
	}
	return Origin{}, fmt.Errorf("no session %q. Give the file, or the start of its identifier", want)
}

// Of lists the sessions that worked in a project, most recent first. An agent may start in one
// folder and work in another, so the calls of the others count too.
func Of(dir string) ([]Origin, error) {
	all, err := origins()
	if err != nil {
		return nil, err
	}
	keep := make([]bool, len(all))
	limit := make(chan struct{}, 8)
	var group sync.WaitGroup
	for i := range all {
		group.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			if where, err := Folder(all[i].File); err == nil && within(where, dir) {
				keep[i] = true
			} else if worked(all[i].File, dir) {
				keep[i], all[i].Away = true, true
			}
		})
	}
	group.Wait()
	var found []Origin
	for i, o := range all {
		if keep[i] {
			found = append(found, o)
		}
	}
	return found, nil
}

// away is how many calls in a folder make it part of the work of a session that started
// elsewhere. Fewer may be only a look.
const away = 5

func worked(file, dir string) bool {
	b, err := os.ReadFile(file)
	if err != nil || bytes.Count(b, []byte(dir)) < away {
		return false
	}
	decoder := open(bytes.NewReader(b))
	calls := 0
	for {
		var r record
		if more, err := next(decoder, &r); err != nil || !more {
			return false
		}
		if r.Message == nil || r.Message.Role != "assistant" {
			continue
		}
		for _, p := range parts(r.Message.Content) {
			if (p.Type == "toolCall" || p.Type == "tool_use") && mentions(string(p.arguments()), dir) {
				if calls++; calls == away {
					return true
				}
			}
		}
	}
}
