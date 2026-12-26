package config

import "github.com/altvoratech/argos/internal/glob"

// Guard has the rules for the actions of agents.
type Guard struct {
	// AllowScripts does not ask about programs whose effects cannot be seen.
	AllowScripts bool     `toml:"allow_scripts"`
	Create       []Create `toml:"create"`
}

// Create protects folders in which new files need the permission of the user.
type Create struct {
	Name    string   `toml:"name"`
	Files   []string `toml:"files"`
	Message string   `toml:"message"`

	FileSet glob.Set `toml:"-"`
}

func (g *Guard) complete(fail func(string, ...any)) {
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

// Judge says who judges the work of agents.
type Judge struct {
	With  string `toml:"with"`
	Model string `toml:"model"`
}
