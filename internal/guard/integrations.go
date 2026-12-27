package guard

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/altvoratech/argos/internal/setup"
)

// Keep only the launcher and evidence of which files we created. Never copy
// settings, tokens or unrelated Claude hooks into the installation record.
type installation struct {
	Launcher string `json:"launcher"`
	Digest   string `json:"digest,omitempty"`
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

// IntegrationRecord is relative to the home directory pinned by the user plan.
func IntegrationRecord(home string) (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	file, err := filepath.Rel(home, filepath.Join(config, "argos", "integrations.json"))
	if err != nil || !filepath.IsLocal(file) {
		return "", errors.New("user integration settings must be inside your home directory; check XDG_CONFIG_HOME")
	}
	return file, nil
}

func installations(plan *setup.Plan, home string) (string, map[string]installation, error) {
	file, err := IntegrationRecord(home)
	if err != nil {
		return "", nil, err
	}
	data, err := plan.ReadLimit(file, 64<<10)
	if err != nil {
		return "", nil, err
	}
	installed := map[string]installation{}
	if data != nil {
		bad := errors.New("invalid Argos integration record; check " + file)
		if json.Unmarshal(data, &installed) != nil || len(installed) == 0 {
			return "", nil, bad
		}
		for agent, record := range installed {
			var path string
			if ConnectionFile(agent, true) == "" || json.Unmarshal([]byte(record.Launcher), &path) != nil || path == "" {
				return "", nil, bad
			}
		}
	}
	return file, installed, nil
}

// AgentAction separates consent to connect from maintenance of existing hooks.
type AgentAction int

const (
	InstallAgent AgentAction = iota
	UpdateAgent
	RemoveAgent
)

type AgentStatus string

const (
	Absent   AgentStatus = "Not installed"
	Current  AgentStatus = "Up to date"
	Outdated AgentStatus = "Update available"
	Review   AgentStatus = "Manual review required"
)

type AgentPlan struct {
	Preview []string
	Status  map[string]AgentStatus
}

// PlanAgents also serves doctor: compare the exact files an update would
// touch without executing any launcher or writing the plan to disk.
func PlanAgents(plan *setup.Plan, dir string, agents []string, user bool, action AgentAction) (AgentPlan, error) {
	var record string
	var installed map[string]installation
	var result AgentPlan
	var err error
	if user {
		if err := CheckUserInstallation(); err != nil {
			return result, err
		}
		record, installed, err = installations(plan, dir)
		if err != nil {
			return result, err
		}
	}
	result.Status = make(map[string]AgentStatus, len(agents))
	var conflicts []error
	changed := false
	for _, agent := range agents {
		file := ConnectionFile(agent, user)
		if file == "" {
			return result, errors.New("choose claude, omp or pi")
		}
		previous := installed[agent]
		status, next, err := planAgent(plan, dir, agent, file, user, action, previous)
		if err != nil {
			result.Status[agent] = Review
			conflicts = append(conflicts, fmt.Errorf("%s: %w", file, err))
			continue
		}
		result.Status[agent] = status
		if status == Outdated {
			verb := "Update"
			if action == RemoveAgent {
				verb = "Remove"
			} else if action == InstallAgent {
				verb = "Install"
			}
			result.Preview = append(result.Preview, verb+" Argos for "+agent+": "+filepath.Join(dir, file))
		}
		if user && previous != next && (action != UpdateAgent || previous.Launcher != "") {
			if action == RemoveAgent {
				delete(installed, agent)
			} else {
				installed[agent] = next
			}
			changed = true
		}
	}
	if len(conflicts) != 0 {
		return result, errors.Join(conflicts...)
	}
	if changed {
		if len(installed) == 0 {
			err = plan.Remove(record)
		} else {
			data, marshalErr := json.MarshalIndent(installed, "", "  ")
			if marshalErr != nil {
				return result, marshalErr
			}
			err = plan.Put(record, append(data, '\n'))
		}
		result.Preview = append(result.Preview, "Update Argos installation record: "+filepath.Join(dir, record))
	}
	return result, err
}

func planAgent(plan *setup.Plan, dir, agent, file string, user bool, action AgentAction, previous installation) (AgentStatus, installation, error) {
	old, err := plan.ReadLimit(file, 1<<20)
	if err != nil {
		return Review, previous, err
	}
	if old == nil && action != InstallAgent {
		if action == RemoveAgent {
			return Absent, installation{}, nil
		}
		return Absent, previous, nil
	}
	command, err := hookPath(agent, dir, user)
	if err != nil {
		return Review, previous, err
	}
	desired := []byte(renderHook(agent, command, user))
	next := installation{Launcher: command}
	erase := action == RemoveAgent
	var write []byte
	if agent == "claude" {
		var prior []byte
		if previous.Launcher != "" && previous.Launcher != command {
			prior = []byte(renderHook(agent, previous.Launcher, user))
		}
		write, err = manageClaude(old, desired, prior, action)
		if errors.Is(err, errNoClaudeHooks) {
			return Absent, previous, nil
		}
		if err != nil {
			return Review, previous, err
		}
		if write == nil {
			if erase {
				return Absent, installation{}, nil
			}
			return Current, previous, nil
		}
		// Only remove an entire settings file if we created it and it is
		// still unchanged. Otherwise replace just the matching groups.
		if old == nil || previous.Digest != "" && previous.Digest == digest(old) {
			next.Digest = digest(write)
		} else {
			erase = false
		}
	} else {
		same := bytes.Equal(old, desired)
		if old != nil && !same && !(previous.Digest != "" && previous.Digest == digest(old) &&
			bytes.HasPrefix(old, []byte("// Created by: argos connect "+agent+"\n"))) && !previousExtension(agent, old, command) {
			return Review, previous, errors.New("differs from the generated extension; review it manually")
		}
		if !erase && (same || old != nil && action == InstallAgent) {
			return Current, previous, nil
		}
		next.Digest = digest(desired)
		write = desired
	}
	if action == RemoveAgent {
		next = installation{}
	}
	if erase {
		err = plan.Remove(file)
	} else {
		err = plan.Put(file, write)
	}
	return Outdated, next, err
}
