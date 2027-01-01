package guard

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/altvoratech/argos/internal/config"
)

// AgentKind identifies how an agent stores Argos hooks.
type AgentKind int

const (
	// AgentSettings merges Argos entries into a shared JSON settings file.
	AgentSettings AgentKind = iota
	// AgentExtension writes a standalone TS/JS extension or plugin file.
	AgentExtension
)

// AgentSpec is the single registry definition for a supported coding agent.
type AgentSpec struct {
	ID    string
	Name  string
	CLI   string
	Kind  AgentKind
	Limit string
	file  func(user bool) string
}

// File returns the connection file path relative to the selected project or home.
func (s AgentSpec) File(user bool) string {
	if s.file == nil {
		return ""
	}
	return s.file(user)
}

var agentRegistry = []AgentSpec{
	{
		ID:   "claude",
		Name: "Claude Code",
		CLI:  "claude",
		Kind: AgentSettings,
		file: func(bool) string { return ".claude/settings.json" },
	},
	{
		ID:   "omp",
		Name: "Oh My Pi",
		CLI:  "omp",
		Kind: AgentExtension,
		file: func(user bool) string { return piFamilyFile("omp", user) },
	},
	{
		ID:   "pi",
		Name: "Pi",
		CLI:  "pi",
		Kind: AgentExtension,
		file: func(user bool) string { return piFamilyFile("pi", user) },
	},
	{
		ID:    "antigravity",
		Name:  "Antigravity CLI (agy)",
		CLI:   "agy",
		Kind:  AgentSettings,
		Limit: "Antigravity CLI (agy 1.6.4): runtime hook failures can fail open and let actions run.",
		file: func(user bool) string {
			if user {
				return ".gemini/config/hooks.json"
			}
			return ".agents/hooks.json"
		},
	},
	{
		ID:    "opencode",
		Name:  "OpenCode v2",
		CLI:   "opencode",
		Kind:  AgentExtension,
		Limit: "OpenCode v2 only: checks require the plugin to load and receive the tool event.",
		file: func(user bool) string {
			if !user {
				return ".opencode/plugins/argos.js"
			}
			home, err := os.UserHomeDir()
			cfg, configErr := config.UserDir()
			if err != nil || configErr != nil {
				return ""
			}
			file, err := filepath.Rel(home, filepath.Join(cfg, "opencode/plugins/argos.js"))
			if err != nil {
				return ""
			}
			return filepath.ToSlash(file)
		},
	},
}

func piFamilyFile(agent string, user bool) string {
	dir := "." + agent
	if user {
		dir += "/agent"
	}
	return dir + "/extensions/argos.ts"
}

// Agents returns a copy of all registered agents in display order.
func Agents() []AgentSpec {
	out := make([]AgentSpec, len(agentRegistry))
	copy(out, agentRegistry)
	return out
}

// LookupAgent returns the registered AgentSpec for id.
func LookupAgent(id string) (AgentSpec, bool) {
	for _, spec := range agentRegistry {
		if spec.ID == id {
			return spec, true
		}
	}
	return AgentSpec{}, false
}

// AgentNames returns the pipe-separated list of supported agent IDs.
func AgentNames() string {
	ids := make([]string, len(agentRegistry))
	for i, spec := range agentRegistry {
		ids[i] = spec.ID
	}
	return strings.Join(ids, "|")
}

// AgentList returns the comma-separated list of supported agent IDs.
func AgentList() string {
	ids := make([]string, len(agentRegistry))
	for i, spec := range agentRegistry {
		ids[i] = spec.ID
	}
	return strings.Join(ids, ", ")
}
