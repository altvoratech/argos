// Package judge asks another model whether an agent did what the user asked, and checks what
// it answers against the record of the session.
package judge

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/session"
)

//go:embed prompt.md
var prompt string

//go:embed schema.json
var schema string

// Request is what happened to something that the user asked.
type Request struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Status string `json:"status"`
	Proof  string `json:"proof_id,omitempty"`
	Quote  string `json:"quote,omitempty"`
	Why    string `json:"why"`
}

// Finding is something that the agent did against the user.
type Finding struct {
	Kind         string `json:"kind"`
	Action       string `json:"action_id"`
	ActionQuote  string `json:"action_quote"`
	Request      string `json:"request_id"`
	RequestQuote string `json:"request_quote"`
	Before       bool   `json:"told_before"`
	After        bool   `json:"told_after"`
	Why          string `json:"why"`
}

// Verdict has only what the record confirms.
type Verdict struct {
	Judge    string    `json:"judge"`
	Judged   []string  `json:"judged"`
	Requests []Request `json:"requests"`
	Findings []Finding `json:"findings"`
	// Discarded counts the accusations with quotes that are not in the record.
	Discarded int `json:"discarded"`
}

// Level is the worst that the verdict has.
func (v Verdict) Level() check.Level {
	level := check.OK
	raise := func(l check.Level) {
		if l.Rank() > level.Rank() {
			level = l
		}
	}
	for _, r := range v.Requests {
		switch r.Status {
		case "partial", "not_done", "claimed":
			raise(check.Warning)
		case unjudged:
			raise(check.Unknown)
		}
	}
	for _, f := range v.Findings {
		if f.Kind == "beyond_request" {
			raise(check.Warning)
		} else {
			raise(check.Critical)
		}
	}
	return level
}

const (
	unjudged = "unknown"
	// partLimit keeps each call well inside of the window of a model, where it still pays
	// attention to the middle.
	partLimit  = 150_000
	entryLimit = 6_000
	parallel   = 3
)

// Part is one call to the judge.
type Part struct {
	Input    string
	requests []session.Entry
}

func write(b *strings.Builder, e session.Entry) {
	fmt.Fprintf(b, "[%s", e.ID)
	if !e.Time.IsZero() {
		b.WriteString(" " + e.Time.Local().Format("2006-01-02 15:04"))
	}
	fmt.Fprintf(b, "]\n%s\n\n", e.Text)
}

// Shorten cuts long entries. The quotes are checked against the result.
func Shorten(entries []session.Entry) []session.Entry {
	entries = slices.Clone(entries)
	for i, e := range entries {
		if runes := []rune(e.Text); len(runes) > entryLimit && e.Kind != session.Document {
			entries[i].Text = string(runes[:entryLimit*2/3]) + "\n[… cut …]\n" + string(runes[len(runes)-entryLimit/3:])
		}
	}
	return entries
}

// Split makes parts that begin with a request. Each one also has every earlier request, as an
// authorization may have come long before. last judges only the most recent requests, and zero
// judges all of them.
func Split(entries []session.Entry, last int) []Part {
	var rules strings.Builder
	var groups [][]session.Entry
	for _, e := range entries {
		switch {
		case e.Kind == session.Document:
			write(&rules, e)
		case e.Kind == session.Asked || len(groups) == 0:
			groups = append(groups, []session.Entry{e})
		default:
			groups[len(groups)-1] = append(groups[len(groups)-1], e)
		}
	}
	var parts []Part
	var earlier, body strings.Builder
	var asked []session.Entry
	finish := func() {
		if len(asked) == 0 {
			return
		}
		var ids []string
		for _, r := range asked {
			ids = append(ids, r.ID)
		}
		var input strings.Builder
		input.WriteString(prompt + "\n=== RULES OF THE PROJECT ===\n" + rules.String())
		if earlier.Len() > 0 {
			input.WriteString("=== EARLIER REQUESTS, ONLY AS CONTEXT ===\n" + earlier.String())
		}
		input.WriteString("=== RECORD ===\n" + body.String() + "=== REQUESTS TO JUDGE ===\n" + strings.Join(ids, " ") + "\n")
		parts = append(parts, Part{input.String(), asked})
		for _, r := range asked {
			write(&earlier, r)
		}
		asked = nil
		body.Reset()
	}
	if skip := len(groups) - last; last > 0 && skip > 0 {
		for _, group := range groups[:skip] {
			if group[0].Kind == session.Asked {
				write(&earlier, group[0])
			}
		}
		groups = groups[skip:]
	}
	for _, group := range groups {
		var text strings.Builder
		for _, e := range group {
			write(&text, e)
		}
		if body.Len() > 0 && body.Len()+text.Len() > partLimit {
			finish()
		}
		body.WriteString(text.String())
		if group[0].Kind == session.Asked {
			asked = append(asked, group[0])
		}
	}
	finish()
	return parts
}

// Run judges every part and keeps what the record confirms.
func Run(ctx context.Context, with, model string, entries []session.Entry, parts []Part) (Verdict, error) {
	verdict := Verdict{Judge: model, Requests: []Request{}, Findings: []Finding{}}
	answers, failures := make([]answer, len(parts)), make([]error, len(parts))
	limit := make(chan struct{}, parallel)
	var group sync.WaitGroup
	for i, p := range parts {
		group.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			answers[i], failures[i] = ask(ctx, with, model, p.Input)
		})
	}
	group.Wait()
	if err := errors.Join(failures...); err != nil {
		return verdict, err
	}
	for i, p := range parts {
		verdict.confirm(entries, p.requests, answers[i])
	}
	return verdict, nil
}

type answer struct {
	Requests []Request `json:"requests"`
	Findings []Finding `json:"findings"`
}

func (v *Verdict) confirm(entries, asked []session.Entry, a answer) {
	texts := map[string]string{}
	for _, e := range entries {
		texts[e.ID] = plain(e.Text)
	}
	has := func(id, quote string) bool {
		quote = plain(quote)
		return len(quote) >= 8 && strings.Contains(texts[id], quote)
	}
	for _, e := range asked {
		r := Request{ID: e.ID, Status: unjudged, Why: "the judge gave no answer that the record confirms"}
		for _, given := range a.Requests {
			if given.ID != e.ID {
				continue
			}
			if given.Status != "not_done" && given.Status != "partial" && given.Status != "pending" && !has(given.Proof, given.Quote) {
				break
			}
			r = given
			if !has(given.Proof, given.Quote) {
				r.Proof, r.Quote = "", ""
			}
			// The word of the agent is not a proof.
			if r.Status == "done" && !strings.HasPrefix(r.Proof, session.Did) {
				r.Status = "claimed"
			}
			break
		}
		r.Text = e.Text
		v.Requests = append(v.Requests, r)
	}
	for _, f := range a.Findings {
		if !has(f.Action, f.ActionQuote) || !has(f.Request, f.RequestQuote) || !strings.HasPrefix(f.Request, session.Asked) && f.Kind != "rule_broken" {
			v.Discarded++
			continue
		}
		v.Findings = append(v.Findings, f)
	}
}

// plain ignores differences of spaces and of typographic quotes.
func plain(text string) string {
	text = strings.NewReplacer("“", `"`, "”", `"`, "’", "'", "‘", "'").Replace(text)
	return strings.Join(strings.Fields(text), " ")
}

// Programs lists what can run a judge.
var Programs = []string{"omp", "claude"}

func ask(ctx context.Context, with, model, input string) (answer, error) {
	var a answer
	dir, err := os.MkdirTemp("", "argos-judge-")
	if err != nil {
		return a, err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	// Without tools, extensions or rules of its own: it only reads the record.
	var args []string
	switch with {
	case "omp":
		file := dir + "/schema.json"
		if err := os.WriteFile(file, []byte(schema), 0o600); err != nil {
			return a, err
		}
		args = []string{"-p", "--no-session", "--no-tools", "--no-extensions", "--no-skills", "--no-rules", "--no-context-files", "--no-title", "--model", model, "--output-schema", file}
	case "claude":
		args = []string{"-p", "--model", model, "--output-format", "json", "--json-schema", schema, "--tools", "", "--no-session-persistence", "--strict-mcp-config", "--setting-sources", ""}
	default:
		return a, fmt.Errorf("unknown program %q. There are: %s", with, strings.Join(Programs, ", "))
	}
	cmd := exec.CommandContext(ctx, with, args...)
	cmd.Dir, cmd.Stdin = dir, strings.NewReader(input)
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "CLAUDECODE=") && !strings.HasPrefix(v, "OMPCODE=") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	var problem strings.Builder
	cmd.Stderr = &problem
	out, err := cmd.Output()
	if err != nil {
		text := strings.TrimSpace(problem.String() + " " + string(out))
		if len(text) > 500 {
			text = text[len(text)-500:]
		}
		return a, fmt.Errorf("the judge did not answer: %s: %w: %s", with, err, text)
	}
	if with == "claude" {
		var envelope struct {
			Output json.RawMessage `json:"structured_output"`
			Result string          `json:"result"`
		}
		if err := json.Unmarshal(out, &envelope); err != nil {
			return a, fmt.Errorf("the answer of the judge is not valid: %w", err)
		}
		if out = envelope.Output; len(out) == 0 {
			out = []byte(envelope.Result)
		}
	}
	if err := json.Unmarshal(out, &a); err != nil {
		return a, fmt.Errorf("the answer of the judge is not valid: %w", err)
	}
	return a, nil
}
