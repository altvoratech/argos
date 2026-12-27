package config

import (
	"regexp"

	"github.com/altvoratech/argos/internal/glob"
)

// Guard has the rules for the actions of agents.
type Guard struct {
	// AllowScripts does not ask about programs whose effects cannot be seen.
	AllowScripts bool     `toml:"allow_scripts"`
	Create       []Create `toml:"create"`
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
		set, err := glob.Compile(r.Files)
		if err != nil {
			fail("%s: files: %v", at, err)
		}
		r.FileSet = set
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
		if r.FileSet, err = glob.Compile(r.Files); err != nil {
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
