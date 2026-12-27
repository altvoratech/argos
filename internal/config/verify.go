package config

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/altvoratech/argos/internal/glob"
)

// Verify has the rules for what enters the repository.
type Verify struct {
	Secrets  *bool      `toml:"secrets"`
	Forbid   []Forbid   `toml:"forbid"`
	Together []Together `toml:"together"`
	Frozen   []Frozen   `toml:"frozen"`
	Target   []Target   `toml:"target"`
	Command  []Command  `toml:"command"`

	// Structure looks for new cycles, files without use and imports that do not exist.
	Structure   bool        `toml:"structure"`
	EntryPoints []string    `toml:"entry_points"`
	Place       []Place     `toml:"place"`
	Reach       []Reach     `toml:"reach"`
	Variables   []Variables `toml:"variables"`

	// Root lists what the first level of the repository may have. A folder ends with a slash.
	Root []string `toml:"root"`
	// Required lists files that the repository must always have.
	Required []string `toml:"required"`
	// Links looks for local links without a target in Markdown files.
	Links       bool     `toml:"links"`
	LinksExcept []string `toml:"links_except"`

	SameKeys []SameKeys `toml:"same_keys"`

	EntrySet, LinksExceptSet glob.Set `toml:"-"`
}

// SecretsEnabled is true unless the project turns the search off.
func (v Verify) SecretsEnabled() bool { return v.Secrets == nil || *v.Secrets }

// Forbid refuses new lines with a pattern.
type Forbid struct {
	Name    string   `toml:"name"`
	Files   []string `toml:"files"`
	Except  []string `toml:"except"`
	Pattern string   `toml:"pattern"`
	Message string   `toml:"message"`

	Regexp             *regexp.Regexp `toml:"-"`
	FileSet, ExceptSet glob.Set       `toml:"-"`
}

// Together refuses a change in some files without a change in others.
type Together struct {
	Name    string   `toml:"name"`
	When    []string `toml:"when"`
	Except  []string `toml:"except"`
	Require []string `toml:"require"`
	Message string   `toml:"message"`

	WhenSet, ExceptSet, RequireSet glob.Set `toml:"-"`
}

// Frozen refuses a change in files that are already in the repository.
type Frozen struct {
	Name    string   `toml:"name"`
	Files   []string `toml:"files"`
	Message string   `toml:"message"`

	FileSet glob.Set `toml:"-"`
}

// Place refuses new files outside of the folders for them.
type Place struct {
	Name    string   `toml:"name"`
	Files   []string `toml:"files"`
	In      []string `toml:"in"`
	Message string   `toml:"message"`

	FileSet, InSet glob.Set `toml:"-"`
}

// Reach refuses that some files depend on others, even through files in between.
type Reach struct {
	Name    string   `toml:"name"`
	From    []string `toml:"from"`
	Except  []string `toml:"except"`
	To      []string `toml:"to"`
	Through []string `toml:"through"`
	Message string   `toml:"message"`

	FromSet, ExceptSet, ToSet, ThroughSet glob.Set `toml:"-"`
}

// Variables refuses that one block of a stylesheet defines a variable that another lacks.
type Variables struct {
	Name      string   `toml:"name"`
	File      string   `toml:"file"`
	Selectors []string `toml:"selectors"`
	Except    []string `toml:"except"`
	Message   string   `toml:"message"`
}

// SameKeys refuses that one translation has a key that another lacks.
type SameKeys struct {
	Name    string   `toml:"name"`
	Files   []string `toml:"files"`
	Message string   `toml:"message"`

	FileSet glob.Set `toml:"-"`
}

// Area is a part of the project that people want to hear about when a change touches it.
type Area struct {
	Name  string   `toml:"name"`
	Files []string `toml:"files"`

	FileSet glob.Set `toml:"-"`
}

// Target refuses a variable that points outside of the allowed hosts.
type Target struct {
	Name  string   `toml:"name"`
	Env   string   `toml:"env"`
	Hosts []string `toml:"hosts"`
}

// Command runs a check that the project already has.
type Command struct {
	Name    string   `toml:"name"`
	Run     string   `toml:"run"`
	On      []string `toml:"on"`
	Files   []string `toml:"files"`
	Timeout Duration `toml:"timeout"`

	FileSet glob.Set `toml:"-"`
}

// Title is what to show about a command. A script of several lines has only its name.
func (c Command) Title() string {
	title := "command/" + c.Name
	if run := strings.TrimSpace(c.Run); !strings.Contains(run, "\n") {
		title += ": " + run
	}
	return title
}

// Events are the moments at which a command can run.
var Events = []string{"commit", "push", "range"}

func (v *Verify) complete(fail func(string, ...any)) {
	seen := map[string]bool{}
	named := func(kind string, i int, name string) string {
		at := "verify." + kind + "/" + name
		if !namePattern.MatchString(name) {
			fail("verify.%s #%d: set a name with letters, digits, dot, dash and underscore", kind, i+1)
		} else if seen[at] {
			fail("%s: repeated name", at)
		}
		seen[at] = true
		return at
	}
	globs := func(at, key string, patterns []string) glob.Set {
		set, err := glob.Compile(patterns)
		if err != nil {
			fail("%s: %s: %v", at, key, err)
		}
		return set
	}
	for i := range v.Forbid {
		r := &v.Forbid[i]
		at := named("forbid", i, r.Name)
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			fail("%s: pattern: %v", at, err)
		} else if re.MatchString("") {
			fail("%s: the pattern is empty or matches any line", at)
		}
		if r.Message == "" {
			fail("%s: set message with what to do instead", at)
		}
		r.Regexp, r.FileSet, r.ExceptSet = re, globs(at, "files", r.Files), globs(at, "except", r.Except)
	}
	for i := range v.Together {
		r := &v.Together[i]
		at := named("together", i, r.Name)
		if len(r.When) == 0 || len(r.Require) == 0 {
			fail("%s: set when and require", at)
		}
		r.WhenSet, r.ExceptSet = globs(at, "when", r.When), globs(at, "except", r.Except)
		r.RequireSet = globs(at, "require", r.Require)
	}
	for i := range v.Frozen {
		r := &v.Frozen[i]
		at := named("frozen", i, r.Name)
		if len(r.Files) == 0 {
			fail("%s: set files", at)
		}
		r.FileSet = globs(at, "files", r.Files)
	}
	v.EntrySet = globs("verify", "entry_points", v.EntryPoints)
	v.LinksExceptSet = globs("verify", "links_except", v.LinksExcept)
	for i := range v.Place {
		r := &v.Place[i]
		at := named("place", i, r.Name)
		if len(r.Files) == 0 || len(r.In) == 0 {
			fail("%s: set files and in", at)
		}
		r.FileSet, r.InSet = globs(at, "files", r.Files), globs(at, "in", r.In)
	}
	for i := range v.Reach {
		r := &v.Reach[i]
		at := named("reach", i, r.Name)
		if len(r.From) == 0 || len(r.To) == 0 {
			fail("%s: set from and to", at)
		}
		r.FromSet, r.ExceptSet = globs(at, "from", r.From), globs(at, "except", r.Except)
		r.ToSet, r.ThroughSet = globs(at, "to", r.To), globs(at, "through", r.Through)
	}
	for i := range v.Variables {
		r := &v.Variables[i]
		at := named("variables", i, r.Name)
		if r.File == "" || len(r.Selectors) < 2 {
			fail("%s: set file and at least two selectors, such as [\":root\", \".dark\"]", at)
		}
	}
	for _, p := range v.Root {
		if _, err := path.Match(p, "x"); err != nil || p == "" || strings.Contains(strings.TrimSuffix(p, "/"), "/") {
			fail("verify.root: invalid name %q: use names of the first level, such as \"*.config.ts\" or \"src/\"", p)
		}
	}
	for _, p := range v.Required {
		if p == "" || p != path.Clean(p) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "../") || strings.ContainsAny(p, "*?") {
			fail("verify.required: invalid file %q: use a path from the root of the repository, without wildcards", p)
		}
	}
	for i := range v.SameKeys {
		r := &v.SameKeys[i]
		at := named("same_keys", i, r.Name)
		if len(r.Files) == 0 {
			fail("%s: set files, such as [\"messages/*.json\"]", at)
		}
		var err error
		if r.FileSet, err = glob.CompileWithRoot(r.Files); err != nil {
			fail("%s: files: %v", at, err)
		}
	}
	for i := range v.Target {
		r := &v.Target[i]
		at := named("target", i, r.Name)
		if r.Env == "" {
			fail("%s: set env with the name of the variable that holds the address", at)
		}
		if len(r.Hosts) == 0 {
			r.Hosts = []string{"localhost", "127.0.0.1", "::1"}
		}
		for j, host := range r.Hosts {
			r.Hosts[j] = strings.ToLower(host)
		}
	}
	for i := range v.Command {
		r := &v.Command[i]
		at := named("command", i, r.Name)
		if strings.TrimSpace(r.Run) == "" {
			fail("%s: set run", at)
		}
		for _, on := range r.On {
			if !slices.Contains(Events, on) {
				fail("%s: on accepts %s", at, strings.Join(Events, ", "))
			}
		}
		duration(&r.Timeout, 5*time.Minute)
		r.FileSet = globs(at, "files", r.Files)
	}
}

// ErrNoRules explains how to enable the verification of a project.
var ErrNoRules = fmt.Errorf("no [verify] table in %s. Add one, even if empty, to look for secrets", FileName)
