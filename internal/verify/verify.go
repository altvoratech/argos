// Package verify applies the rules of a project to what is about to enter its repository.
package verify

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/repo"
)

// Finding is one broken rule.
type Finding struct {
	Rule    string `json:"rule"`
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
	Commit  string `json:"commit,omitempty"`
	Message string `json:"message"`
}

// Names lists the rules of a configuration, in the order in which they run.
func Names(v config.Verify) []string {
	var names []string
	if v.SecretsEnabled() {
		names = append(names, "secrets")
	}
	for _, r := range v.Forbid {
		names = append(names, "forbid/"+r.Name)
	}
	for _, r := range v.Together {
		names = append(names, "together/"+r.Name)
	}
	for _, r := range v.Frozen {
		names = append(names, "frozen/"+r.Name)
	}
	for _, r := range v.Place {
		names = append(names, "place/"+r.Name)
	}
	if len(v.Root) > 0 {
		names = append(names, "root")
	}
	if len(v.Required) > 0 {
		names = append(names, "required")
	}
	if v.Links {
		names = append(names, "links")
	}
	for _, r := range v.SameKeys {
		names = append(names, "same_keys/"+r.Name)
	}
	if v.Structure {
		names = append(names, structureRules...)
	}
	for _, r := range v.Reach {
		names = append(names, "reach/"+r.Name)
	}
	for _, r := range v.Variables {
		names = append(names, "variables/"+r.Name)
	}
	for _, r := range v.Target {
		names = append(names, "target/"+r.Name)
	}
	for _, r := range v.Command {
		names = append(names, "command/"+r.Name)
	}
	return names
}

// Static applies the rules that only read the changes. want selects them by name.
func Static(v config.Verify, want func(string) bool, changes []repo.Change) ([]Finding, error) {
	var found []Finding
	if v.SecretsEnabled() && want("secrets") {
		var err error
		if found, err = secrets(changes); err != nil {
			return nil, err
		}
	}
	for _, r := range v.Forbid {
		if name := "forbid/" + r.Name; want(name) {
			found = append(found, forbid(name, r, changes)...)
		}
	}
	for _, r := range v.Together {
		if name := "together/" + r.Name; want(name) {
			found = append(found, together(name, r, changes)...)
		}
	}
	for _, r := range v.Frozen {
		if name := "frozen/" + r.Name; want(name) {
			found = append(found, frozen(name, r, changes)...)
		}
	}
	return found, nil
}

// forbid only looks at added lines, so that a new rule does not require cleaning up the past.
func forbid(name string, r config.Forbid, changes []repo.Change) []Finding {
	var found []Finding
	for _, c := range changes {
		if excused(name, c.Message) {
			continue
		}
		for _, block := range c.Added {
			if len(r.Files) > 0 && !r.FileSet.Match(block.File) || r.ExceptSet.Match(block.File) {
				continue
			}
			line := block.Line
			for text := range strings.Lines(block.Text) {
				if r.Regexp.MatchString(strings.TrimSuffix(text, "\n")) {
					found = append(found, Finding{name, block.File, line, c.Commit, r.Message})
				}
				line++
			}
		}
	}
	return found
}

// together joins the commits: a push may bring the second file in a later one.
func together(name string, r config.Together, changes []repo.Change) []Finding {
	var trigger *Finding
	var files []string
	for _, c := range changes {
		files = append(files, c.Files...)
		if trigger != nil || excused(name, c.Message) {
			continue
		}
		if i := slices.IndexFunc(c.Files, func(f string) bool { return r.WhenSet.Match(f) && !r.ExceptSet.Match(f) }); i >= 0 {
			trigger = &Finding{Rule: name, File: c.Files[i], Commit: c.Commit,
				Message: fmt.Sprintf("changed without %s. %s", strings.Join(r.Require, " or "), r.Message)}
		}
	}
	if trigger == nil || r.RequireSet.Any(files) {
		return nil
	}
	return []Finding{*trigger}
}

// frozen reads each commit on its own: once in the history, somebody may have used the file.
func frozen(name string, r config.Frozen, changes []repo.Change) []Finding {
	var found []Finding
	for _, c := range changes {
		if excused(name, c.Message) {
			continue
		}
		for _, file := range c.Existing {
			if r.FileSet.Match(file) {
				found = append(found, Finding{Rule: name, File: file, Commit: c.Commit,
					Message: strings.TrimSpace("already in the repository and cannot change. " + r.Message)})
			}
		}
	}
	return found
}

const minReason = 10

var excuse = regexp.MustCompile(`^Argos-Allow: (\S+) - (.+)$`)

// excused reads "Argos-Allow: together/tokens - reason" from the message of a commit. The
// exception stays in the history with its reason.
func excused(rule, message string) bool {
	for line := range strings.Lines(message) {
		line = strings.TrimSpace(line)
		if line == "# ------------------------ >8 ------------------------" {
			return false // Below it, git commit --verbose shows the diff.
		}
		if m := excuse.FindStringSubmatch(line); m != nil && m[1] == rule && utf8.RuneCountInString(strings.TrimSpace(m[2])) >= minReason {
			return true
		}
	}
	return false
}

// Commands returns the ones that apply to an event and to the files that changed. An empty
// event is any of them.
func Commands(v config.Verify, want func(string) bool, event string, changes []repo.Change) []config.Command {
	var files []string
	for _, c := range changes {
		files = append(files, c.Files...)
	}
	var apply []config.Command
	for _, r := range v.Command {
		if want("command/"+r.Name) && (len(r.On) == 0 || event == "" || slices.Contains(r.On, event)) && (len(r.Files) == 0 || r.FileSet.Any(files)) {
			apply = append(apply, r)
		}
	}
	return apply
}

// Targets checks where the variables of the environment point to.
func Targets(v config.Verify, want func(string) bool) []Finding {
	var found []Finding
	for _, r := range v.Target {
		if name := "target/" + r.Name; want(name) {
			if err := target(r); err != nil {
				found = append(found, Finding{Rule: name, Message: err.Error()})
			}
		}
	}
	return found
}
