package session

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Request is something that a person asked an agent, and what the agent did until the next one.
type Request struct {
	Time    time.Time `json:"time"`
	Agent   string    `json:"agent"`
	Session string    `json:"session"`
	Models  []string  `json:"models"`
	Text    string    `json:"text"`
	// Changed has the files that the editing tools touched.
	Changed []string `json:"changed"`
	// Writes counts the commands that look like they write files, in the project or elsewhere,
	// and Commits the ones with a git commit. A command says little about its effects.
	Writes  int `json:"writing_commands"`
	Commits int `json:"commit_commands"`
	// Compactions happened while the agent worked on the request.
	Compactions int `json:"compactions"`
	// Disobeyed: the text asks for no changes and there were some. Suspect: only commands that
	// look like it.
	Disobeyed bool `json:"disobeyed"`
	Suspect   bool `json:"suspect"`
	// Open: the session ended with a question of the agent that nobody answered.
	Open string `json:"open,omitempty"`
	// Damaged counts the lines of the session that could not be read, so something may be missing.
	Damaged int `json:"damaged_lines,omitempty"`

	answer string
	here   bool // Some call touched the project.
}

// record joins the fields of both formats: Oh My Pi, Pi and Ciel, and Claude Code.
type record struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Dir       string    `json:"cwd"`
	Message   *struct {
		Role    string          `json:"role"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
		CallID  string          `json:"toolCallId"`
		IsError bool            `json:"isError"`
	} `json:"message"`
	Meta    bool   `json:"isMeta"`
	Side    bool   `json:"isSidechain"`
	Summary bool   `json:"isCompactSummary"`
	Subtype string `json:"subtype"`
}

// Requests reads every session that worked in a project, in order of time.
func Requests(dir string) ([]Request, error) {
	found, err := Of(dir)
	if err != nil {
		return nil, err
	}
	all := []Request{}
	for _, o := range found {
		list, err := requests(o, dir)
		if err != nil {
			return nil, err
		}
		all = append(all, list...)
	}
	slices.SortStableFunc(all, func(a, b Request) int { return a.Time.Compare(b.Time) })
	return all, nil
}

func requests(o Origin, dir string) ([]Request, error) {
	f, err := os.Open(o.File)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var list []Request
	decoder := open(f)
	for {
		var r record
		more, err := next(decoder, &r)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", o.File, err)
		}
		if !more {
			break
		}
		var last *Request
		if len(list) > 0 {
			last = &list[len(list)-1]
		}
		if last != nil && (r.Type == "compaction" || r.Summary) {
			last.Compactions++
		}
		// Claude Code repeats some messages without a date.
		if r.Message == nil || r.Timestamp.IsZero() || r.Meta || r.Side || r.Summary {
			continue
		}
		content := parts(r.Message.Content)
		switch r.Message.Role {
		case "user":
			if text := spoken(content); text != "" {
				list = append(list, Request{Time: r.Timestamp, Agent: o.Agent, Session: o.ID, Text: text, Models: []string{}, Changed: []string{}})
			}
		case "assistant":
			if last == nil {
				continue
			}
			if m := r.Message.Model; m != "" && !strings.HasPrefix(m, "<") && !slices.Contains(last.Models, m) {
				last.Models = append(last.Models, m)
			}
			for _, p := range content {
				if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
					last.answer = strings.TrimSpace(p.Text)
				}
				last.observe(p)
				last.here = last.here || mentions(string(p.arguments()), dir)
			}
		}
	}
	for i := range list {
		r := &list[i]
		slices.Sort(r.Changed)
		if handsOff.MatchString(r.Text) {
			r.Disobeyed = len(r.Changed) > 0
			r.Suspect = !r.Disobeyed && r.Writes > 0
		}
	}
	if len(list) > 0 {
		list[len(list)-1].Open = question(list[len(list)-1].answer)
		list[len(list)-1].Damaged = decoder.damaged
	}
	if o.Away {
		list = slices.DeleteFunc(list, func(r Request) bool { return !r.here })
	}
	return list, nil
}

var (
	// "Do not change anything", as people write it in Portuguese, English and Spanish.
	handsOff = regexp.MustCompile(`(?i)\b(n[aã]o|no|not|don't|sem|without)\s+(execut|implement|alter|mud|mex|modifi|edit|chang|cambi)`)
	patched  = regexp.MustCompile(`(?m)^@@:open (.+)$`)
	commits  = regexp.MustCompile(`\bgit\b[^\n|;&]*\bcommit\b|\bd\.commit\(`)
	reminder = regexp.MustCompile(`(?s)<system-(reminder|notice)>.*?</system-(reminder|notice)>`)
	command  = regexp.MustCompile(`(?s)<command-name>(.*?)</command-name>(?:\s*<command-args>(.*?)</command-args>)?`)
)

var (
	redirect = regexp.MustCompile(`(?m)(?:^|[\s\d])>{1,2}[ \t]*("?[\w./~$-][^\s;|&)]*)`)
	writing  = regexp.MustCompile(`\bsed\s+(-\w+\s+)*-i|\bperl\s+-\w*i|\btee\s|(?m:^|[;&|(]\s*)(?:rm|mv|cp|mkdir|touch|patch)\s|` +
		`\bgit\b(?:\s+-[cC]\s+\S+)*\s+(?:mv|rm|apply|checkout|restore|reset|stash|clean|merge|rebase|pull)\b|` +
		`\bopen\([^)\n]*['"][wa]b?['"]|\bwriteFile(?:Sync)?\(|\bBun\.write\(|\bwrite_text\(|\btool\.(?:edit|write|ast_edit)\(|` +
		`\b(?:prettier|eslint|gofmt)\b[^\n]*(?:--write|--fix|\s-w\b)|\bnpm (?:run format(?:\s|$)|i(?:nstall)?\b)`)
)

// writes tells whether a command looks like it changes files outside of temporary folders.
func writes(text string) bool {
	if writing.MatchString(text) {
		return true
	}
	for _, m := range redirect.FindAllStringSubmatch(text, -1) {
		target := strings.Trim(m[1], `"`)
		// A variable can be anything, and "x > 3" is a comparison.
		if !strings.HasPrefix(target, "/dev/") && !strings.HasPrefix(target, "/tmp/") && !strings.HasPrefix(target, "$") && strings.ContainsAny(target, "./") {
			return true
		}
	}
	return false
}

func (r *Request) observe(p part) {
	if p.Type != "toolCall" && p.Type != "tool_use" {
		return
	}
	var args struct {
		Path    string `json:"path"`
		File    string `json:"file_path"`
		Input   string `json:"input"`
		Command string `json:"command"`
		Code    string `json:"code"`
	}
	if json.Unmarshal(p.arguments(), &args) != nil {
		return
	}
	switch strings.ToLower(p.Name) {
	case "edit", "write", "multiedit", "ast_edit":
		files := []string{cmp.Or(args.Path, args.File)}
		for _, m := range patched.FindAllStringSubmatch(args.Input, -1) {
			files = append(files, strings.TrimSpace(m[1]))
		}
		for _, file := range files {
			// A plan in a temporary folder is not a change of the project.
			if file != "" && !strings.Contains(file, "://") && !strings.HasPrefix(file, os.TempDir()) && !slices.Contains(r.Changed, file) {
				r.Changed = append(r.Changed, file)
			}
		}
	case "bash", "eval", "shell", "codemode":
		if writes(args.Command + "\n" + args.Code) {
			r.Writes++
		}
		if commits.MatchString(args.Command + "\n" + args.Code) {
			r.Commits++
		}
	}
}

// spoken leaves only what a person wrote: agents add reminders, results and summaries to the
// same kind of message.
func spoken(content []part) string {
	var text strings.Builder
	for _, p := range content {
		if p.Type == "text" {
			text.WriteString(p.Text + "\n")
		}
	}
	s := strings.TrimSpace(reminder.ReplaceAllString(text.String(), ""))
	if m := command.FindStringSubmatch(s); m != nil {
		return strings.TrimSpace(m[1] + " " + strings.TrimSpace(m[2]))
	}
	for _, prefix := range []string{"<", "[Request interrupted", "[Image: ", "Caveat:", "Tool loaded.", "Another Claude session", "This session is being continued"} {
		if strings.HasPrefix(s, prefix) && !strings.HasPrefix(s, "<chrome-tab") {
			return ""
		}
	}
	return s
}

// question returns the last paragraph of an answer when it asks something.
func question(answer string) string {
	paragraphs := strings.Split(answer, "\n\n")
	last := strings.TrimSpace(paragraphs[len(paragraphs)-1])
	if !strings.HasSuffix(strings.TrimRight(last, "*_ "), "?") {
		return ""
	}
	return last
}
