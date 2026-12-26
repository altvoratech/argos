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

func installations(plan *setup.Plan, home string) (string, map[string]installation, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", nil, err
	}
	file, err := filepath.Rel(home, filepath.Join(config, "argos", "integrations.json"))
	if err != nil || !filepath.IsLocal(file) {
		return "", nil, errors.New("user integration settings must be inside your home directory; check XDG_CONFIG_HOME")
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

// PlanAgents previews user installation, refresh or removal. Project removal
// uses the generated templates, without leaving any record in the checkout.
func PlanAgents(plan *setup.Plan, dir string, agents []string, user, remove bool) ([]string, error) {
	var record string
	var installed map[string]installation
	var err error
	if user {
		record, installed, err = installations(plan, dir)
		if err != nil {
			return nil, err
		}
	}
	var preview []string
	changed := false
	for _, agent := range agents {
		file := ConnectionFile(agent, user)
		if file == "" {
			return nil, errors.New("choose claude, omp or pi")
		}
		command, err := hookPath(agent, dir, user)
		if err != nil {
			return nil, err
		}
		old, err := plan.ReadLimit(file, 1<<20)
		if err != nil {
			return nil, err
		}
		previous, tracked := installed[agent]
		next := installation{Launcher: command}
		desired := []byte(renderHook(agent, command, user))
		action := "Install"
		if remove {
			action = "Remove"
		} else if old != nil {
			action = "Update"
		}
		var write []byte
		var erase bool
		switch {
		case old == nil && remove:
			// An extension may have already been removed by the user.
		case agent == "claude":
			var prior []byte
			if tracked {
				prior = []byte(renderHook(agent, previous.Launcher, user))
			}
			write, err = manageClaude(old, desired, prior, remove)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", file, err)
			}
			// Delete a settings file only if we created it and the whole
			// file is still ours. Otherwise remove matching groups only.
			if old == nil || previous.Digest != "" && previous.Digest == digest(old) {
				erase = remove && write != nil
				next.Digest = previous.Digest
				if write != nil {
					next.Digest = digest(write)
				}
			}
		default:
			if old != nil && !bytes.Equal(old, desired) && !(tracked && previous.Digest == digest(old) && bytes.HasPrefix(old, []byte("// Created by: argos connect "+agent+"\n"))) &&
				!previousExtension(agent, old, command) {
				return nil, fmt.Errorf("%s differs from the generated extension; review it manually", file)
			}
			next.Digest = digest(desired)
			erase = remove
			if !remove && !bytes.Equal(old, desired) {
				write = desired
			}
		}
		if erase {
			err = plan.Remove(file)
		} else if write != nil {
			err = plan.Put(file, write)
		}
		if err != nil {
			return nil, err
		}
		if erase || write != nil {
			preview = append(preview, action+" Argos for "+agent+": "+filepath.Join(dir, file))
		}
		if user {
			if remove && tracked {
				delete(installed, agent)
				changed = true
			} else if !remove && next != previous {
				installed[agent] = next
				changed = true
				if write == nil {
					preview = append(preview, "Register matching "+agent+" integration: "+filepath.Join(dir, file))
				}
			}
		}
	}
	if changed {
		if len(installed) == 0 {
			err = plan.Remove(record)
		} else {
			data, marshalErr := json.MarshalIndent(installed, "", "  ")
			if marshalErr != nil {
				return nil, marshalErr
			}
			err = plan.Put(record, append(data, '\n'))
		}
		preview = append(preview, "Update Argos installation record: "+filepath.Join(dir, record))
	}
	return preview, err
}
