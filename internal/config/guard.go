package config

import (
	"regexp"
	"strings"

	"github.com/altvoratech/argos/internal/glob"
)

// Guard has the rules for the actions of agents.
type Guard struct {
	// AllowScripts does not ask about programs whose effects cannot be seen.
	AllowScripts bool     `toml:"allow_scripts"`
	Create       []Create `toml:"create"`
	Deny         []Deny   `toml:"deny"`
	Skills       *Skills  `toml:"skills"`
	Log          struct {
		Enabled bool `toml:"enabled"`
	} `toml:"log"`
}

// Create protects folders in which new files need the permission of the user.
type Create struct {
	Name    string   `toml:"name"`
	Files   []string `toml:"files"`
	Message string   `toml:"message"`

	FileSet glob.Set `toml:"-"`
}

// Deny refuses a file operation or command without prompting. An omitted
// expression is different from an empty expression (which matches everything).
type Deny struct {
	Name    string   `toml:"name"`
	Files   []string `toml:"files"`
	Except  []string `toml:"except"`
	On      []string `toml:"on"`
	Pattern *string  `toml:"pattern"`
	Command *string  `toml:"command"`
	Enabled *bool    `toml:"enabled"`
	Message string   `toml:"message"`

	FileSet, ExceptSet   glob.Set       `toml:"-"`
	PatternRE, CommandRE *regexp.Regexp `toml:"-"`
}

func (r *Deny) Active() bool { return r.Enabled == nil || *r.Enabled }

func (r *Deny) complete(at string, fail func(string, ...any)) {
	expression := func(key, raw string) *regexp.Regexp {
		re, err := regexp.Compile(raw)
		if err != nil || strings.TrimSpace(raw) == "" {
			fail("%s: set a valid, non-empty %s regular expression", at, key)
		}
		return re
	}
	if r.Command != nil {
		if r.Files != nil || r.Except != nil || r.Pattern != nil {
			fail("%s: command cannot be combined with files, except or pattern", at)
		}
		if r.On == nil {
			r.On = []string{"execute"}
		}
		if len(r.On) != 1 || r.On[0] != "execute" {
			fail("%s: command accepts only execute", at)
		}
		r.CommandRE = expression("command", *r.Command)
		return
	}
	if r.Pattern != nil {
		r.PatternRE = expression("pattern", *r.Pattern)
		if r.Files == nil {
			r.Files = []string{"**"}
		}
	}
	if len(r.Files) == 0 {
		fail("%s: set files, pattern or command", at)
	}
	var err error
	if r.FileSet, err = glob.CompileLocal(r.Files, true); err != nil {
		fail("%s: files: %v", at, err)
	}
	if r.ExceptSet, err = glob.CompileLocal(r.Except, true); err != nil {
		fail("%s: except: %v", at, err)
	}
	if r.On == nil {
		r.On = []string{"write"}
	}
	if len(r.On) == 0 {
		fail("%s: on must not be empty", at)
	}
	for _, action := range r.On {
		switch action {
		case "create", "write":
		case "delete", "read", "execute":
			if r.Pattern != nil {
				fail("%s: pattern accepts only create and write", at)
			}
		default:
			fail("%s: on accepts create, write, delete, read and execute", at)
		}
	}
}

func (g *Guard) complete(fail func(string, ...any)) {
	if g.Skills != nil {
		g.Skills.complete(fail)
	}
	seen := map[string]bool{}
	for i := range g.Create {
		r := &g.Create[i]
		at := "guard.create/" + r.Name
		if !namePattern.MatchString(r.Name) {
			fail("guard.create #%d: set a name with letters, digits, dot, dash and underscore", i+1)
		} else if seen[at] {
			fail("%s: repeated name", at)
		}
		seen[at] = true
		if len(r.Files) == 0 {
			fail("%s: set files", at)
		}
		set, err := glob.CompileLocal(r.Files, false)
		if err != nil {
			fail("%s: files: %v", at, err)
		}
		r.FileSet = set
	}
	for i := range g.Deny {
		r := &g.Deny[i]
		at := "guard.deny/" + r.Name
		if !namePattern.MatchString(r.Name) || seen[at] {
			fail("guard.deny #%d: set a valid, unique name", i+1)
		}
		seen[at] = true
		r.complete(at, fail)
	}
}

// Skills only affects connected agents when explicitly enabled.
type Skills struct {
	Enabled      bool           `toml:"enabled"`
	CheckContext bool           `toml:"check_context"`
	OnMissing    string         `toml:"on_missing"`
	OnCompact    string         `toml:"on_compact"`
	MaxAge       Duration       `toml:"max_age"`
	MaxUses      int            `toml:"max_uses"`
	Require      []RequireSkill `toml:"require"`
}

// RequireSkill asks for every listed skill before a matching file operation.
type RequireSkill struct {
	Name    string   `toml:"name"`
	Files   []string `toml:"files"`
	Skills  []string `toml:"skills"`
	On      []string `toml:"on"`
	Message string   `toml:"message"`

	FileSet glob.Set `toml:"-"`
}

var skillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidSkillName accepts Agent Skills directory names, never paths.
func ValidSkillName(name string) bool {
	return len(name) <= 64 && skillName.MatchString(name)
}

func (s *Skills) complete(fail func(string, ...any)) {
	if s.OnMissing == "" {
		s.OnMissing = "ask"
	}
	if s.OnMissing != "ask" && s.OnMissing != "deny" {
		fail("guard.skills.on_missing must be ask or deny")
	}
	if s.OnCompact == "" {
		s.OnCompact = "invalidate"
	}
	if s.OnCompact != "invalidate" && s.OnCompact != "off" {
		fail("guard.skills.on_compact must be invalidate or off")
	}
	if s.MaxUses < 0 {
		fail("guard.skills.max_uses cannot be negative")
	}
	if s.Enabled && len(s.Require) == 0 {
		fail("guard.skills: add at least one [[guard.skills.require]]")
	}
	names := map[string]bool{}
	hasArgos := false
	for i := range s.Require {
		r := &s.Require[i]
		at := "guard.skills.require/" + r.Name
		if !namePattern.MatchString(r.Name) || names[r.Name] {
			fail("guard.skills.require #%d: set a valid, unique name", i+1)
		}
		names[r.Name] = true
		if len(r.Files) == 0 || len(r.Skills) == 0 {
			fail("%s: set files and skills", at)
		}
		var err error
		if r.FileSet, err = glob.CompileLocal(r.Files, false); err != nil {
			fail("%s: files: %v", at, err)
		}
		seen := map[string]bool{}
		for _, name := range r.Skills {
			if !ValidSkillName(name) || seen[name] {
				fail("%s: use distinct skill names with lowercase letters, digits and single hyphens", at)
			}
			seen[name] = true
			hasArgos = hasArgos || name == "argos" || name == "argos-reconcile"
		}
		if r.On == nil {
			r.On = []string{"write"}
		}
		if len(r.On) == 0 {
			fail("%s: on must not be empty", at)
		}
		for _, action := range r.On {
			if action != "write" && action != "read" {
				fail("%s: on accepts read and write", at)
			}
		}
	}
	if s.Enabled && s.CheckContext && !hasArgos {
		fail("guard.skills.check_context needs a rule requiring argos or argos-reconcile")
	}
}

// Judge says who judges the work of agents.
type Judge struct {
	With  string `toml:"with"`
	Model string `toml:"model"`
}
