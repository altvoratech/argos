// Package docscan reconciles working-tree documentation with project changes.
// Unlike verify, it is advisory and never decides what enters Git.
package docscan

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/souei"
)

type Report struct {
	ChangeSet
	Documents []Document
	Missing   []string
	Broken    []Issue
	Review    []Issue
	Souei     *souei.Context
}

type Issue struct {
	Document, Reason, Target string
	Line                     int
}

type Group struct {
	Label string
	Paths []string
}

func (r *Report) Groups() []Group {
	return []Group{{"Committed", r.Committed}, {"Staged", r.Staged}, {"Unstaged", r.Unstaged}, {"Untracked", r.Untracked}}
}

// Inputs skips history and link parsing on the guard's critical path.
func Inputs(ctx context.Context, root string) (*Report, error) {
	paths, err := Paths(ctx, root)
	if err != nil {
		return nil, err
	}
	docs, err := inventory(root, paths, false)
	if err != nil {
		return nil, err
	}
	return &Report{ChangeSet: ChangeSet{Paths: paths}, Documents: docs}, nil
}

func Survey(ctx context.Context, root, since string) (*Report, error) {
	changes, err := Changes(ctx, root, since)
	if err != nil {
		return nil, err
	}
	docs, err := Inventory(root, changes.Paths)
	if err != nil {
		return nil, err
	}
	return &Report{ChangeSet: changes, Documents: docs}, nil
}

// Fingerprint describes the inputs to the guide, not a copy of the code.
// Ordinary edits to existing source files must not interrupt every action.
func (r *Report) Fingerprint(settings []byte) string {
	h := sha256.New()
	fmt.Fprintf(h, "%x\x00", sha256.Sum256(settings))
	for _, name := range r.Paths {
		fmt.Fprintf(h, "%s\x00", name)
	}
	for _, doc := range r.Documents {
		fmt.Fprintf(h, "%s\x00%s\x00", doc.Path, doc.Digest)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func Analyze(ctx context.Context, root, since string, verify *config.Verify, enrich bool) (*Report, error) {
	r, err := Survey(ctx, root, since)
	if err != nil {
		return nil, err
	}
	changed := make(map[string]string)
	for _, paths := range [][]string{r.Committed, r.Staged, r.Unstaged, r.Untracked} {
		for _, name := range paths {
			changed[name] = "changed"
		}
	}
	direct := slices.Sorted(maps.Keys(changed))
	if enrich {
		info, err := souei.ProjectContext(ctx, root, direct)
		if err != nil {
			return nil, err
		}
		info.Affected = slices.DeleteFunc(info.Affected, func(name string) bool { return !SafePath(name) })
		for _, path := range info.Affected {
			if changed[path] == "" {
				changed[path] = "dependent (Souei)"
			}
		}
		r.Souei = &info
	}
	for _, doc := range r.Documents {
		seen := make(map[string]bool)
		for _, ref := range doc.References {
			if seen[ref.Path] {
				continue
			}
			seen[ref.Path] = true
			if ref.Missing {
				issue := Issue{doc.Path, "missing reference", ref.Path, ref.Line}
				if doc.Kind == "active" {
					r.Broken = append(r.Broken, issue)
				} else {
					issue.Reason = doc.Kind + ": " + issue.Reason
					r.Review = append(r.Review, issue)
				}
			} else if reason := affected(changed, direct, ref.Path); reason != "" && doc.Kind == "active" {
				r.Review = append(r.Review, Issue{doc.Path, reason, ref.Path, ref.Line})
			}
		}
	}
	if verify != nil {
		for _, name := range verify.Required {
			if _, found := slices.BinarySearch(r.Paths, name); !found && SafePath(name) {
				r.Missing = append(r.Missing, name)
			}
		}
		for _, rule := range verify.Together {
			for _, name := range direct {
				if !rule.WhenSet.Match(name) || rule.ExceptSet.Match(name) {
					continue
				}
				for _, doc := range r.Documents {
					if rule.RequireSet.Match(doc.Path) {
						r.Review = append(r.Review, Issue{doc.Path, "together/" + rule.Name, name, 0})
					}
				}
				break
			}
		}
	}
	return r, nil
}

func affected(changed map[string]string, sorted []string, name string) string {
	if why := changed[name]; why != "" {
		return why
	}
	prefix := name + "/"
	if i, _ := slices.BinarySearch(sorted, prefix); i < len(sorted) && strings.HasPrefix(sorted[i], prefix) {
		return "changed below"
	}
	return ""
}
