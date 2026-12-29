package cli

import (
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/docscan"
	"github.com/altvoratech/argos/internal/glob"
	"github.com/altvoratech/argos/internal/skills"
	"github.com/altvoratech/argos/internal/verify"
)

type reviewItem struct {
	label             string
	unmatched         bool
	id                string // an existing named rule
	field             string
	values            []string
	addRoot, dropRoot string
	skill             skills.Skill // empty Path means a missing requirement
}

func reviewItems(root string, c *config.Config, changes docscan.ChangeSet, installed []skills.Skill) ([]reviewItem, error) {
	var items []reviewItem
	// No matching files is evidence, not a recommendation to remove a ban.
	rule := func(id, field string, values []string, match glob.Set) {
		item := reviewItem{label: id, id: id, field: field, values: values}
		if len(values) != 0 {
			item.label += "  " + field + ": " + strings.Join(values, ", ")
			if len(match) != 0 && !match.Any(changes.Paths) {
				item.unmatched = true
				item.label += "  [no current match]"
			}
		}
		items = append(items, item)
	}
	if v := c.Verify; v != nil {
		if len(v.Root) > 0 {
			// Never turn an untracked filename into a suggested policy or
			// accidentally enable directory restrictions on a files-only list.
			roots := make(map[string]bool)
			if changes.Git {
				for _, file := range changes.Paths {
					if _, untracked := slices.BinarySearch(changes.Untracked, file); untracked {
						continue
					}
					name, _, dir := strings.Cut(file, "/")
					if dir {
						name += "/"
					}
					if _, seen := roots[name]; !seen {
						roots[name] = !strings.ContainsAny(name, `*?[]{}!\`) && verify.RestrictedRoot(v.Root, file) != ""
					}
				}
			}
			for _, name := range slices.Sorted(maps.Keys(roots)) {
				if !roots[name] {
					continue
				}
				if _, count, err := verify.Redact(name); err != nil {
					return nil, err
				} else if count == 0 {
					items = append(items, reviewItem{label: "Allow in verify.root: " + name, addRoot: name})
				}
			}
			for _, name := range v.Root {
				if strings.ContainsAny(name, `*?[]\`) || !docscan.SafePath(strings.TrimSuffix(name, "/")) {
					continue
				}
				if _, err := os.Lstat(filepath.Join(root, strings.TrimSuffix(name, "/"))); os.IsNotExist(err) {
					items = append(items, reviewItem{label: "Remove absent entry from verify.root: " + name, dropRoot: name})
				}
			}
		}
		if len(v.Required) > 0 {
			label := "verify.required: " + strings.Join(v.Required, ", ")
			missing := false
			for _, file := range v.Required {
				if _, present := slices.BinarySearch(changes.Paths, file); !present && docscan.SafePath(file) {
					label += "  [missing: " + file + "]"
					missing = true
				}
			}
			items = append(items, reviewItem{label: label, id: "verify.required", field: "required", values: v.Required, unmatched: missing})
		}
		for _, r := range v.Frozen {
			rule("verify.frozen/"+r.Name, "files", r.Files, r.FileSet)
		}
		for _, r := range v.Forbid {
			rule("verify.forbid/"+r.Name, "files", r.Files, r.FileSet)
		}
		for _, r := range v.Together {
			rule("verify.together/"+r.Name, "when", r.When, r.WhenSet)
		}
		for _, r := range v.Place {
			rule("verify.place/"+r.Name, "files", r.Files, r.FileSet)
		}
		for _, r := range v.Reach {
			rule("verify.reach/"+r.Name, "from", r.From, r.FromSet)
		}
		for _, r := range v.SameKeys {
			rule("verify.same_keys/"+r.Name, "files", r.Files, r.FileSet)
		}
		for _, r := range v.Command {
			rule("verify.command/"+r.Name, "files", r.Files, r.FileSet)
		}
		for _, r := range v.Variables {
			rule("verify.variables/"+r.Name, "", nil, nil)
		}
		for _, r := range v.Target {
			rule("verify.target/"+r.Name, "", nil, nil)
		}
	}
	required := map[string]bool{}
	if g := c.Guard; g != nil {
		for _, r := range g.Create {
			rule("guard.create/"+r.Name, "files", r.Files, r.FileSet)
		}
		for _, r := range g.Deny {
			if r.Command != nil {
				rule("guard.deny/"+r.Name, "", nil, nil)
			} else {
				rule("guard.deny/"+r.Name, "files", r.Files, r.FileSet)
			}
		}
		if g.Skills != nil {
			for _, r := range g.Skills.Require {
				rule("guard.skills.require/"+r.Name, "skills", r.Skills, r.FileSet)
				for _, name := range r.Skills {
					required[name] = true
				}
			}
		}
	}
	for _, s := range installed {
		used := required[s.Name]
		delete(required, s.Name)
		if s.Name == "argos" || s.Name == "argos-reconcile" {
			continue
		}
		status := "optional"
		if used {
			status = "also remove from requirements"
		}
		items = append(items, reviewItem{label: "Archive " + path.Dir(s.Path) + "/ (" + status + ")", skill: s})
	}
	for _, name := range slices.Sorted(maps.Keys(required)) {
		if name == "argos" || name == "argos-reconcile" {
			continue
		}
		items = append(items, reviewItem{label: "Remove missing skill from requirements: " + name, skill: skills.Skill{Name: name}})
	}
	return items, nil
}

// A directory or skill disappearing is not consent to discard a rule. Only
// selected items participate; rule numbers refer to this exact inventory.
func selectChanges(p *prompts, c *config.Config, items []reviewItem, selected map[int]bool) ([]config.RuleEdit, []skills.Skill, error) {
	changes := make(map[string]config.RuleEdit)
	retired := make(map[string]bool)
	var archive []skills.Skill
	var roots []string
	for i, item := range items {
		if !selected[i] {
			continue
		}
		switch {
		case item.addRoot != "" || item.dropRoot != "":
			if roots == nil {
				roots = slices.Clone(c.Verify.Root)
			}
			if item.addRoot != "" {
				roots = append(roots, item.addRoot)
			} else {
				roots = slices.DeleteFunc(roots, func(name string) bool { return name == item.dropRoot })
			}
		case item.skill.Name != "":
			retired[item.skill.Name] = true
			if item.skill.Path != "" {
				archive = append(archive, item.skill)
			}
		default:
			mode := "edit"
			if item.field == "" {
				if !p.yes("Remove "+item.id+"?", false) {
					continue
				}
				mode = "remove"
			} else if item.id != "verify.required" {
				mode = p.choose(item.id+": 1 keep / 2 edit "+item.field+" / 3 remove rule", "keep", "keep", "edit", "remove")
			}
			switch mode {
			case "remove":
				changes[item.id] = config.RuleEdit{ID: item.id, Remove: true}
			case "edit":
				text := p.line(item.id + " — new " + item.field + " (comma-separated; Enter keeps current):")
				if text == "" {
					continue
				}
				values := strings.Split(text, ",")
				for j := range values {
					values[j] = strings.TrimSpace(values[j])
					if values[j] == "" {
						return nil, nil, fmt.Errorf("%s: empty value", item.id)
					}
				}
				if !slices.Equal(item.values, values) {
					changes[item.id] = config.RuleEdit{ID: item.id, Values: values}
				}
			}
		}
	}
	if p.err != nil {
		return nil, nil, p.err
	}
	if roots != nil {
		isDir := func(s string) bool { return strings.HasSuffix(s, "/") }
		if len(roots) == 0 || slices.ContainsFunc(c.Verify.Root, isDir) && !slices.ContainsFunc(roots, isDir) {
			return nil, nil, fmt.Errorf("keep at least one entry of the same kind to avoid turning off root checks")
		}
		changes["verify.root"] = config.RuleEdit{ID: "verify.root", Values: roots}
	}
	if c.Guard != nil && c.Guard.Skills != nil {
		s := c.Guard.Skills
		remaining, hasContext := 0, false
		for _, r := range s.Require {
			id := "guard.skills.require/" + r.Name
			edit := changes[id]
			if edit.Remove {
				continue
			}
			names := r.Skills
			if edit.Values != nil {
				names = edit.Values
				if slices.ContainsFunc(names, func(name string) bool { return retired[name] }) {
					return nil, nil, fmt.Errorf("%s: cannot require a retired skill", id)
				}
			} else if slices.ContainsFunc(names, func(name string) bool { return retired[name] }) {
				names = slices.DeleteFunc(slices.Clone(names), func(name string) bool { return retired[name] })
				changes[id] = config.RuleEdit{ID: id, Values: names, Remove: len(names) == 0}
			}
			remaining += len(names)
			hasContext = hasContext || slices.Contains(names, "argos") || slices.Contains(names, "argos-reconcile")
		}
		if s.Enabled && remaining == 0 {
			changes["guard.skills.enabled"] = config.RuleEdit{ID: "guard.skills.enabled", Values: []string{"false"}}
		}
		if s.Enabled && s.CheckContext && !hasContext {
			changes["guard.skills.check_context"] = config.RuleEdit{ID: "guard.skills.check_context", Values: []string{"false"}}
		}
	}
	edits := make([]config.RuleEdit, 0, len(changes))
	for _, id := range slices.Sorted(maps.Keys(changes)) {
		edits = append(edits, changes[id])
	}
	return edits, archive, nil
}

func showItems(items []reviewItem) {
	fmt.Println("Rules and project skills — no match does not mean obsolete. Unlisted uses may exist.")
	for i, item := range items {
		fmt.Printf("  %d. %s\n", i+1, check.Clean(item.label))
	}
}
