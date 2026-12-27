package verify

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/glob"
	"github.com/altvoratech/argos/internal/repo"
	"github.com/altvoratech/argos/internal/souei"
)

// The parts of verify.structure.
var structureRules = []string{"structure/cycles", "structure/orphans", "structure/unresolved"}

// Structure compares the project before and after and reports only what the change made
// worse: a rule can be adopted without fixing everything first.
func Structure(ctx context.Context, v config.Verify, want func(string) bool, git repo.Git, span repo.Span, changes []repo.Change) ([]Finding, error) {
	active := func(name string) bool {
		return want(name) && !slices.ContainsFunc(changes, func(c repo.Change) bool { return excused(name, c.Message) })
	}
	var found []Finding
	places := slices.DeleteFunc(slices.Clone(v.Place), func(r config.Place) bool { return !active("place/" + r.Name) })
	keys := slices.DeleteFunc(slices.Clone(v.SameKeys), func(r config.SameKeys) bool { return !active("same_keys/" + r.Name) })
	top, documents, needed := len(v.Root) > 0 && active("root"), v.Links && active("links"), len(v.Required) > 0 && active("required")
	if len(places)+len(keys) > 0 || top || documents || needed {
		old, now, err := paths(ctx, git, span)
		if err != nil {
			return nil, err
		}
		for _, r := range places {
			found = append(found, place(r, old, now)...)
		}
		if top {
			found = append(found, root(v.Root, old, now)...)
		}
		if needed {
			found = append(found, required(v.Required, now)...)
		}
		before, after := tree{rev: span.Base, none: span.Base == "", paths: old}, tree{rev: span.Tip, paths: now}
		if documents {
			some, err := brokenLinks(ctx, v.LinksExceptSet, git, before, after)
			if err != nil {
				return nil, err
			}
			found = append(found, some...)
		}
		for _, r := range keys {
			some, err := sameKeys(ctx, r, git, before, after)
			if err != nil {
				return nil, err
			}
			found = append(found, some...)
		}
	}

	reach := slices.DeleteFunc(slices.Clone(v.Reach), func(r config.Reach) bool { return !active("reach/" + r.Name) })
	variables := slices.DeleteFunc(slices.Clone(v.Variables), func(r config.Variables) bool { return !active("variables/" + r.Name) })
	var parts []string
	if v.Structure {
		parts = slices.DeleteFunc(slices.Clone(structureRules), func(name string) bool { return !active(name) })
	}
	if len(reach)+len(variables)+len(parts) == 0 {
		return found, nil
	}
	before, after, err := maps(ctx, git, span, len(variables) > 0)
	if err != nil {
		return nil, err
	}
	for _, part := range parts {
		switch part {
		case "structure/cycles":
			found = append(found, cycles(before, after)...)
		case "structure/orphans":
			found = append(found, orphans(before, after, v.EntrySet)...)
		case "structure/unresolved":
			found = append(found, unresolved(before, after)...)
		}
	}
	for _, r := range reach {
		found = append(found, reaches(r, before, after)...)
	}
	for _, r := range variables {
		some, err := sameVariables(r, before, after)
		if err != nil {
			return nil, err
		}
		found = append(found, some...)
	}
	return found, nil
}

func paths(ctx context.Context, git repo.Git, span repo.Span) (before, after []string, err error) {
	if span.Base != "" {
		if before, err = git.Paths(ctx, span.Base); err != nil {
			return nil, nil, err
		}
	}
	after, err = git.Paths(ctx, span.Tip)
	return before, after, err
}

func maps(ctx context.Context, git repo.Git, span repo.Span, styles bool) (before, after *souei.Map, err error) {
	program, err := souei.Find(git.Dir)
	if err != nil {
		return nil, nil, err
	}
	scan := func(rev string) (*souei.Map, error) {
		dir, err := git.Export(ctx, rev)
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(dir)
		return souei.Scan(ctx, program, filepath.Join(dir, "files"), styles)
	}
	before = &souei.Map{}
	var group sync.WaitGroup
	var failed error
	if span.Base != "" {
		group.Go(func() { before, failed = scan(span.Base) })
	}
	after, err = scan(span.Tip)
	group.Wait()
	return before, after, errors.Join(err, failed)
}

func place(r config.Place, before, after []string) []Finding {
	known := map[string]bool{}
	for _, file := range before {
		known[file] = true
	}
	var found []Finding
	for _, file := range after {
		if !known[file] && r.FileSet.Match(file) && !r.InSet.Match(file) {
			found = append(found, Finding{Rule: "place/" + r.Name, File: file,
				Message: strings.TrimSpace(fmt.Sprintf("must be in %s. %s", strings.Join(r.In, " or "), r.Message))})
		}
	}
	return found
}

// reaches reports each forbidden file once, however many files depend on it.
func reaches(r config.Reach, before, after *souei.Map) []Finding {
	path := func(m *souei.Map, file string) []string {
		return m.Path(file, r.ToSet.Match, r.ThroughSet.Match)
	}
	shortest, count := map[string][]string{}, map[string]int{}
	for _, file := range sorted(after.Files) {
		if !r.FromSet.Match(file) || r.ExceptSet.Match(file) || r.ToSet.Match(file) {
			continue
		}
		steps := path(after, file)
		if steps == nil || before.Files[file] != nil && path(before, file) != nil {
			continue
		}
		target := steps[len(steps)-1]
		count[target]++
		if old := shortest[target]; old == nil || len(steps) < len(old) {
			shortest[target] = steps
		}
	}
	var found []Finding
	for _, target := range sorted(shortest) {
		message := strings.Join(shortest[target], " → ")
		if others := count[target] - 1; others > 0 {
			message += fmt.Sprintf(" (and %d more)", others)
		}
		found = append(found, Finding{Rule: "reach/" + r.Name, File: shortest[target][0], Message: strings.TrimSpace(message + ". " + r.Message)})
	}
	return found
}

func unresolved(before, after *souei.Map) []Finding {
	var found []Finding
	for _, name := range sorted(after.Files) {
		for _, target := range after.Files[name].Unresolved {
			if old := before.Files[name]; old == nil || !slices.Contains(old.Unresolved, target) {
				found = append(found, Finding{Rule: "structure/unresolved", File: name, Message: "imports " + target + ", which does not exist"})
			}
		}
	}
	return found
}

func orphans(before, after *souei.Map, entries glob.Set) []Finding {
	var found []Finding
	for _, name := range sorted(after.Files) {
		if !after.Files[name].Orphan || convention(name) || entries.Match(name) {
			continue
		}
		message := "nobody imports it"
		if old := before.Files[name]; old != nil {
			if old.Orphan {
				continue
			}
			message += " any more"
		}
		found = append(found, Finding{Rule: "structure/orphans", File: name,
			Message: message + ". Remove it, use it or list it in entry_points"})
	}
	return found
}

// Frameworks, test runners and agent hosts find these by name.
var (
	routeFiles = []string{
		"page", "layout", "template", "default", "loading", "error", "global-error", "not-found", "global-not-found",
		"forbidden", "unauthorized", "route", "robots", "sitemap", "manifest", "icon", "apple-icon", "opengraph-image", "twitter-image",
	}
	rootFiles = []string{"proxy", "middleware", "instrumentation", "instrumentation-client", "mdx-components"}
)

func convention(name string) bool {
	dir, base := path.Split(name)
	ext := path.Ext(base)
	if (dir == ".omp/extensions/" || dir == ".pi/extensions/" || dir == ".opencode/plugins/") && (ext == ".ts" || ext == ".js") {
		return true
	}
	base = strings.TrimSuffix(base, ext)
	return strings.Contains(base, ".stories") || strings.Contains("/"+dir, "/__mocks__/") ||
		slices.Contains(rootFiles, base) && (dir == "" || strings.HasSuffix("/"+dir, "/src/")) ||
		slices.Contains(routeFiles, base) && strings.Contains("/"+dir, "/app/")
}

// cycles reports each group of files that depend on one another once, by a connection that
// was not in a cycle before.
func cycles(before, after *souei.Map) []Finding {
	never := func(string) bool { return false }
	back := func(m *souei.Map, from, to string) []string {
		if file := m.Files[from]; file == nil || !slices.Contains(file.Imports, to) || slices.Contains(file.Types, to) {
			return nil
		}
		return m.Path(to, func(name string) bool { return name == from }, never)
	}
	var found []Finding
	reported := map[string]bool{}
	for _, name := range sorted(after.Files) {
		for _, to := range after.Files[name].Imports {
			if reported[name] && reported[to] {
				continue
			}
			steps := back(after, name, to)
			if steps == nil || back(before, name, to) != nil {
				continue
			}
			for _, step := range steps {
				reported[step] = true
			}
			found = append(found, Finding{Rule: "structure/cycles", File: name,
				Message: "depends on itself: " + name + " → " + strings.Join(steps, " → ")})
		}
	}
	return found
}

func sameVariables(r config.Variables, before, after *souei.Map) ([]Finding, error) {
	_, old := variables(r, before)
	lines, now := variables(r, after)
	all := map[string]bool{}
	for _, selector := range r.Selectors {
		if now[selector] == nil {
			// In an old commit, they may not exist yet.
			if before.Files == nil {
				return nil, fmt.Errorf("variables/%s: no %s in %s", r.Name, selector, r.File)
			}
			return nil, nil
		}
		for name := range now[selector] {
			all[name] = true
		}
	}
	var found []Finding
	for _, selector := range r.Selectors {
		var missing []string
		for _, name := range sorted(all) {
			// It was already missing if another selector had it before.
			was := !old[selector][name] && slices.ContainsFunc(r.Selectors, func(s string) bool { return old[s][name] })
			if !now[selector][name] && !was {
				missing = append(missing, name)
			}
		}
		if len(missing) > 0 {
			found = append(found, Finding{Rule: "variables/" + r.Name, File: r.File, Line: lines[selector],
				Message: strings.TrimSpace(fmt.Sprintf("%s does not define %s. %s", selector, strings.Join(missing, ", "), r.Message))})
		}
	}
	return found, nil
}

// variables has, for each selector, where it starts and the names that it defines. Rules
// inside of @media and similar blocks only hold sometimes and do not count.
func variables(r config.Variables, m *souei.Map) (map[string]int, map[string]map[string]bool) {
	lines, names := map[string]int{}, map[string]map[string]bool{}
	for _, rule := range m.Styles {
		if rule.File != r.File || !slices.Contains(r.Selectors, rule.Selector) ||
			slices.ContainsFunc(rule.Context, func(block string) bool { return !strings.HasPrefix(block, "@layer") }) {
			continue
		}
		if names[rule.Selector] == nil {
			lines[rule.Selector], names[rule.Selector] = rule.Line, map[string]bool{}
		}
		for name := range rule.Rules {
			if strings.HasPrefix(name, "--") && !slices.Contains(r.Except, name) {
				names[rule.Selector][name] = true
			}
		}
	}
	return lines, names
}

func sorted[V any](m map[string]V) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
