package session

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Report has only numbers, names of tools and paths. The text of the session stays out.
type Report struct {
	Dir         string       `json:"dir"`
	Models      []string     `json:"models"`
	Start       time.Time    `json:"start"`
	End         time.Time    `json:"end"`
	Requests    int          `json:"requests"`
	Responses   int          `json:"responses"`
	Compactions []Compaction `json:"compactions"`
	Window      Window       `json:"window"`
	Sent        Sent         `json:"sent"`
	Sources     []Source     `json:"sources"`
	Bands       []Band       `json:"bands"`
	Side        []Side       `json:"side"`
	// Reads is how many times the agent used the tool that reads files. Without it, what was
	// read again is unknown, because commands do not say which files they show.
	Reads     int           `json:"reads"`
	Repeated  Repeated      `json:"repeated"`
	Forgotten Repeated      `json:"forgotten"`
	Largest   []Content     `json:"largest"`
	Files     []FileReading `json:"files"`
}

// Window is the size of what went to the model in each response, in tokens.
type Window struct {
	Peak    int `json:"peak"`
	Average int `json:"average"`
	Last    int `json:"last"`
	// Fixed is the part with instructions and tools, present in every response.
	Fixed int `json:"fixed"`
}

// Sent adds up all responses. The same content counts each time that it is sent.
type Sent struct {
	Tokens int     `json:"tokens"`
	Cached int     `json:"cached"`
	Output int     `json:"output"`
	Cost   float64 `json:"cost"`
}

// Compaction is a moment at which the agent replaced its history with a summary.
type Compaction struct {
	Time   time.Time `json:"time"`
	Before int       `json:"before"`
	After  int       `json:"after"`
	// Again has the files opened before and again until the next one, and what that took.
	Again  int `json:"files_read_again"`
	Tokens int `json:"tokens_read_again"`
}

// Source is where the content came from.
type Source struct {
	Name string `json:"name"`
	// Count is how many contents, Tokens their size and Sent the size times the responses
	// that carried them.
	Count  int `json:"count"`
	Tokens int `json:"tokens"`
	Sent   int `json:"sent"`
}

// Band groups the responses by the size of the window.
type Band struct {
	From      int     `json:"from"`
	Responses int     `json:"responses"`
	Cost      float64 `json:"cost"`
	Calls     int     `json:"calls"`
	Failures  int     `json:"failures"`
	// Wait is the median time to the first token, in seconds.
	Wait float64 `json:"wait"`
}

// BandEnd is where the band i stops.
func (r *Report) BandEnd(i int) int { return r.Bands[i].From + bandSize }

// Side is what the agent program asks the model by itself, such as titles.
type Side struct {
	Purpose string  `json:"purpose"`
	Count   int     `json:"count"`
	Tokens  int     `json:"tokens"`
	Cost    float64 `json:"cost"`
}

// Repeated counts contents that had already been in the window.
type Repeated struct {
	Count  int `json:"count"`
	Tokens int `json:"tokens"`
}

// Content is one result that stayed in the window.
type Content struct {
	Tool    string `json:"tool"`
	Target  string `json:"target,omitempty"`
	Tokens  int    `json:"tokens"`
	Carried int    `json:"carried_by"`
	Sent    int    `json:"sent"`
}

// FileReading says when the agent last opened a file of the project.
type FileReading struct {
	Path string    `json:"path"`
	Last time.Time `json:"last"`
	// Compactions is how many happened since then. With zero, it is still in the window.
	Compactions int `json:"compactions_since"`
}

// imageChars makes an image weigh about 1,500 tokens next to the text of the same response.
const imageChars = 6000

// bandSize is the width of a Band, in tokens.
const bandSize = 60000

type content struct {
	source, tool, target string
	args                 string
	text                 string
	chars, position      int
	epoch                int
	tokens, carried      int
}

type response struct {
	prompt, output, epoch, position int
}

// Measure reads a session. files are the paths of the project, to find which ones the agent
// opened.
func Measure(input io.Reader, files []string) (*Report, error) {
	entries, err := read(input)
	if err != nil {
		return nil, err
	}
	r := &Report{Compactions: []Compaction{}, Sources: []Source{}, Bands: []Band{}, Side: []Side{}, Largest: []Content{}, Files: []FileReading{}}
	for _, e := range entries {
		if e.Type == "session" {
			r.Dir = e.Dir
		}
		if e.Type == "model_usage" && e.Usage != nil {
			i := slices.IndexFunc(r.Side, func(s Side) bool { return s.Purpose == e.Purpose })
			if i < 0 {
				i, r.Side = len(r.Side), append(r.Side, Side{Purpose: e.Purpose})
			}
			r.Side[i].Count++
			r.Side[i].Tokens += e.Usage.prompt()
			r.Side[i].Cost += e.Usage.Cost.Total
		}
	}
	slices.SortStableFunc(r.Side, func(a, b Side) int { return cmp.Compare(b.Cost, a.Cost) })

	way := active(entries)
	if len(way) == 0 {
		return nil, fmt.Errorf("the session has no messages")
	}
	r.Start, r.End = way[0].Timestamp, way[len(way)-1].Timestamp
	contents, responses, waits := r.walk(way)
	if len(responses) == 0 {
		return nil, fmt.Errorf("the session has no answers of a model")
	}
	size(contents, responses)
	carry(contents, responses, way)
	r.window(responses)
	r.sources(contents, responses)
	r.repeats(contents)
	r.reading(contents, way, files)
	for from, w := range waits {
		slices.Sort(w)
		for i := range r.Bands {
			if r.Bands[i].From == from {
				r.Bands[i].Wait = w[len(w)/2]
			}
		}
	}
	return r, nil
}

// walk collects contents and responses in order.
func (r *Report) walk(way []entry) ([]*content, []response, map[int][]float64) {
	var contents []*content
	var responses []response
	waits := map[int][]float64{}
	calls := map[string]part{}
	caller := map[string]int{} // The band of the response that made each call.
	band := func(from int) *Band {
		i := slices.IndexFunc(r.Bands, func(b Band) bool { return b.From == from })
		if i < 0 {
			i, r.Bands = len(r.Bands), append(r.Bands, Band{From: from})
		}
		return &r.Bands[i]
	}
	add := func(c content, raw json.RawMessage, position int) {
		var text strings.Builder
		for _, p := range parts(raw) {
			if p.Type == "text" {
				text.WriteString(p.Text)
			} else {
				c.chars += imageChars
			}
		}
		c.text = text.String()
		c.chars += len(c.text)
		c.position, c.epoch = position, len(r.Compactions)
		if c.chars > 0 {
			contents = append(contents, &c)
		}
	}
	for position, e := range way {
		m := e.Message
		switch {
		case e.Type == "compaction":
			r.Compactions = append(r.Compactions, Compaction{Time: e.Timestamp, Before: e.Before, After: e.After})
		case e.Type == "custom_message":
			add(content{source: "notices of the agent program"}, e.Content, position)
		case m == nil:
		case m.Role == "user":
			if !m.Steering {
				r.Requests++
			}
			add(content{source: "messages of the user"}, m.Content, position)
		case m.Role == "toolResult":
			call := calls[m.CallID]
			c := content{source: "tool " + m.ToolName, tool: m.ToolName, args: string(call.Arguments)}
			var args struct{ Path string }
			if json.Unmarshal(call.Arguments, &args) == nil {
				c.target = args.Path
			}
			add(c, m.Content, position)
			b := band(caller[m.CallID])
			b.Calls++
			if m.IsError {
				b.Failures++
			}
		case m.Role == "assistant":
			// A request that failed before the model answered sent nothing that we know of.
			if m.Usage == nil || m.Usage.prompt() == 0 {
				continue
			}
			u := *m.Usage
			if !slices.Contains(r.Models, m.Model) {
				r.Models = append(r.Models, m.Model)
			}
			r.Window.Fixed = max(r.Window.Fixed, m.Snapshot.Fixed)
			r.Sent.Tokens += u.prompt()
			r.Sent.Cached += u.CacheRead
			r.Sent.Output += u.Output
			r.Sent.Cost += u.Cost.Total
			from := u.prompt() / bandSize * bandSize
			b := band(from)
			b.Responses++
			b.Cost += u.Cost.Total
			if m.Wait > 0 {
				waits[from] = append(waits[from], m.Wait/1000)
			}
			for _, p := range parts(m.Content) {
				if p.Type == "toolCall" {
					calls[p.ID], caller[p.ID] = p, from
				}
			}
			responses = append(responses, response{u.prompt(), u.Output, len(r.Compactions), position})
		default:
			add(content{source: "notices of the agent program"}, m.Content, position)
		}
	}
	r.Responses = len(responses)
	slices.SortFunc(r.Bands, func(a, b Band) int { return cmp.Compare(a.From, b.From) })
	return contents, responses, waits
}

// size gives each content its part of how much the prompt really grew. Where that is not
// known, as right after a compaction, it uses the average of the rest of the session.
func size(contents []*content, responses []response) {
	var tokens, chars int
	groups := make([][]*content, len(responses))
	next := 0
	for i, resp := range responses {
		for next < len(contents) && contents[next].position < resp.position {
			groups[i] = append(groups[i], contents[next])
			next++
		}
	}
	grown := func(i int) (int, bool) {
		if i == 0 || responses[i].epoch != responses[i-1].epoch {
			return 0, false
		}
		n := responses[i].prompt - responses[i-1].prompt - responses[i-1].output
		return n, n > 0
	}
	weight := func(group []*content) (sum int) {
		for _, c := range group {
			sum += c.chars
		}
		return sum
	}
	for i, group := range groups {
		if n, ok := grown(i); ok && len(group) > 0 {
			tokens, chars = tokens+n, chars+weight(group)
		}
	}
	average := 0.25
	if chars > 0 {
		average = float64(tokens) / float64(chars)
	}
	for i, group := range groups {
		rate := average
		if n, ok := grown(i); ok && len(group) > 0 {
			rate = float64(n) / float64(weight(group))
		}
		for _, c := range group {
			c.tokens = int(float64(c.chars) * rate)
		}
	}
	for _, c := range contents[next:] {
		c.tokens = int(float64(c.chars) * average) // Not sent yet.
	}
}

// carry counts the responses that had each content in the window. A compaction takes out
// what comes before the first entry that it keeps.
func carry(contents []*content, responses []response, way []entry) {
	positions := make(map[string]int, len(way))
	for i, e := range way {
		positions[e.ID] = i
	}
	type cut struct{ at, before int }
	var cuts []cut
	for i, e := range way {
		if e.Type == "compaction" {
			before, ok := positions[e.FirstKept]
			if !ok {
				before = i
			}
			cuts = append(cuts, cut{i, before})
		}
	}
	for _, c := range contents {
		until := len(way)
		for _, cut := range cuts {
			if cut.at > c.position && c.position < cut.before {
				until = cut.at
				break
			}
		}
		for _, resp := range responses {
			if resp.position > c.position && resp.position < until {
				c.carried++
			}
		}
	}
}

func (r *Report) window(responses []response) {
	for _, resp := range responses {
		r.Window.Peak = max(r.Window.Peak, resp.prompt)
	}
	r.Window.Average = r.Sent.Tokens / len(responses)
	r.Window.Last = responses[len(responses)-1].prompt
}

func (r *Report) sources(contents []*content, responses []response) {
	add := func(name string, count, tokens, sent int) {
		i := slices.IndexFunc(r.Sources, func(s Source) bool { return s.Name == name })
		if i < 0 {
			i, r.Sources = len(r.Sources), append(r.Sources, Source{Name: name})
		}
		r.Sources[i].Count += count
		r.Sources[i].Tokens += tokens
		r.Sources[i].Sent += sent
	}
	known := r.Window.Fixed * len(responses)
	add("instructions and tools", 1, r.Window.Fixed, known)
	for _, c := range contents {
		sent := c.tokens * c.carried
		add(c.source, 1, c.tokens, sent)
		known += sent
		if c.tool != "" {
			r.Largest = append(r.Largest, Content{c.tool, c.target, c.tokens, c.carried, sent})
		}
	}
	add("answers of the model and summaries", len(responses), r.Sent.Output, max(0, r.Sent.Tokens-known))
	slices.SortStableFunc(r.Sources, func(a, b Source) int { return cmp.Compare(b.Sent, a.Sent) })
	slices.SortStableFunc(r.Largest, func(a, b Content) int { return cmp.Compare(b.Sent, a.Sent) })
	r.Largest = r.Largest[:min(10, len(r.Largest))]
}

// repeats finds contents that the window already had, letter by letter, and files opened
// again because a compaction took them out.
func (r *Report) repeats(contents []*content) {
	type seen struct{ epoch int }
	same := map[string]seen{}
	opened := map[string]int{} // The last period in which each file was read.
	again := make([]map[string]bool, len(r.Compactions)+1)
	for _, c := range contents {
		if c.tool == "" {
			continue
		}
		// Short results, such as "ok", are equal by chance.
		if len(c.text) >= 200 {
			if old, ok := same[c.text]; ok && old.epoch == c.epoch {
				r.Repeated.Count++
				r.Repeated.Tokens += c.tokens
			}
			same[c.text] = seen{c.epoch}
		}
		if c.tool != "read" || c.target == "" {
			continue
		}
		r.Reads++
		file := withoutLines(c.target)
		last, before := opened[file]
		if before && last < c.epoch || again[c.epoch][file] {
			if again[c.epoch] == nil {
				again[c.epoch] = map[string]bool{}
			}
			again[c.epoch][file] = true
			r.Forgotten.Count++
			r.Forgotten.Tokens += c.tokens
			r.Compactions[c.epoch-1].Tokens += c.tokens
		}
		opened[file] = c.epoch
	}
	for i := range r.Compactions {
		r.Compactions[i].Again = len(again[i+1])
	}
}

// withoutLines removes a selector such as ":10-20" from the argument of a read.
func withoutLines(target string) string {
	if i := strings.LastIndex(target, ":"); i > 0 && !strings.Contains(target[i:], "/") {
		return target[:i]
	}
	return target
}

// reading looks for the paths of the project in the arguments of every call. A command that
// lists a folder does not open its files, so the results do not count.
func (r *Report) reading(contents []*content, way []entry, files []string) {
	last := map[string]*content{}
	for _, c := range contents {
		if c.tool == "" || c.tool == "todo" {
			continue
		}
		for _, file := range files {
			// Names such as "README.md" appear in other paths and in prose.
			if strings.Contains(file, "/") && strings.Contains(c.args, file) || path.Clean(withoutLines(c.target)) == file ||
				withoutLines(c.target) == filepath.Join(r.Dir, file) {
				last[file] = c
			}
		}
	}
	for _, file := range files {
		if c := last[file]; c != nil {
			r.Files = append(r.Files, FileReading{file, way[c.position].Timestamp, len(r.Compactions) - c.epoch})
		}
	}
}
