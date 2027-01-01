package guard

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"unicode/utf8"

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/setup"
)

// Keep only the launcher and evidence of which files we created. Never copy
// settings, tokens or unrelated Claude hooks into the installation record.
type installation struct {
	Launcher string `json:"launcher"`
	Digest   string `json:"digest,omitempty"`
	Template string `json:"template,omitempty"`
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func templateDigest(agent string, user bool) string {
	return digest([]byte(renderHook(agent, `"ARGOS_PATH"`, user)))[:12]
}

// IntegrationRecord is relative to the home directory pinned by the user plan.
func IntegrationRecord(home string) (string, error) {
	config, err := config.UserDir()
	if err != nil {
		return "", err
	}
	file, err := filepath.Rel(home, filepath.Join(config, "argos", "integrations.json"))
	if err != nil || !filepath.IsLocal(file) {
		return "", errors.New("user integration settings must be inside your home directory; check XDG_CONFIG_HOME")
	}
	return filepath.ToSlash(file), nil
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
		spec, ok := LookupAgent(agent)
		if !ok {
			return result, errors.New("choose " + AgentList())
		}
		file := spec.File(user)
		if file == "" {
			return result, errors.New("choose " + AgentList())
		}
		previous := installed[agent]
		status, next, err := planAgent(plan, dir, spec, file, user, action, previous)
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

func planAgent(plan *setup.Plan, dir string, spec AgentSpec, file string, user bool, action AgentAction, previous installation) (AgentStatus, installation, error) {
	agent := spec.ID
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
	next := installation{Launcher: command, Template: templateDigest(agent, user)}
	erase := action == RemoveAgent
	var write []byte
	if spec.Kind == AgentSettings {
		var prior []byte
		if previous.Launcher != "" && previous.Launcher != command {
			prior = []byte(renderHook(agent, previous.Launcher, user))
		}
		write, err = manageSettings(agent, old, desired, prior, action)
		if errors.Is(err, errNoClaudeHooks) || errors.Is(err, errNoAntigravityHooks) {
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

var errNoAntigravityHooks = errors.New("no Argos hooks in Antigravity settings")

// AntigravityInstalled is for duplicate detection only. A disabled or
// modified group still needs manual review before connecting another scope.
func AntigravityInstalled(data []byte) bool {
	var groups map[string]json.RawMessage
	return json.Unmarshal(data, &groups) == nil && groups["argos"] != nil
}

// Antigravity keeps one named group per integration, not Claude's per-event
// arrays. Only a complete group from this installation belongs to Argos.
func manageSettings(agent string, old, desired, previous []byte, action AgentAction) ([]byte, error) {
	if agent == "claude" {
		return manageClaude(old, desired, previous, action)
	}
	if old == nil {
		return desired, nil
	}
	decode := func(data []byte) map[string]any {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		var groups map[string]any
		if decoder.Decode(&groups) != nil {
			return nil
		}
		return groups
	}
	decoder := json.NewDecoder(bytes.NewReader(old))
	decoder.UseNumber()
	groups := decode(old)
	if groups == nil || !utf8.Valid(old) || !json.Valid(old) || !uniqueJSONKeys(decoder) {
		return nil, errors.New("cannot merge Antigravity hooks: invalid JSON object or duplicate key")
	}
	want := decode(desired)["argos"]
	if want == nil {
		return nil, errors.New("invalid Antigravity hook template")
	}
	for name, group := range groups {
		if name != "argos" {
			encoded, err := json.Marshal(group)
			if err != nil || bytes.Contains(encoded, []byte("--adapter=antigravity")) {
				return nil, errors.New("possible Argos hook in another Antigravity group; review it manually")
			}
		}
	}
	current, present := groups["argos"]
	if !present {
		if action == UpdateAgent {
			return nil, errNoAntigravityHooks
		}
		if action == RemoveAgent {
			return nil, nil
		}
	} else {
		same := reflect.DeepEqual(current, want)
		if !same && (previous == nil || !reflect.DeepEqual(current, decode(previous)["argos"])) {
			return nil, errors.New("modified or conflicting Argos group in Antigravity hooks; review it manually")
		}
		if action == InstallAgent || action == UpdateAgent && same {
			return nil, nil
		}
	}
	if action == RemoveAgent {
		delete(groups, "argos")
	} else {
		groups["argos"] = want
	}
	data, err := json.MarshalIndent(groups, "", "  ")
	if err != nil {
		return nil, err
	}
	if len(data) >= 1<<20 {
		return nil, setup.ErrTooLarge
	}
	return append(data, '\n'), nil
}
