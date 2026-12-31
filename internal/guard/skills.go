package guard

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/altvoratech/argos/internal/lang"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/policy"
	"github.com/altvoratech/argos/internal/skills"
)

type requirement struct {
	root, name   string
	rule         *config.RequireSkill
	settings     *config.Skills
	action, path string
	moreTargets  bool
}

type requirements []requirement

// Collect across all paths in the action. One tool call costs at most one
// use of each skill, and a missing prerequisite cannot consume another one.
func (needs *requirements) collect(root string, settings *config.Skills) func(string, string) []policy.Finding {
	return func(rel, action string) []policy.Finding {
		if action == "write" {
			if filepath.Separator == '\\' {
				rel = strings.ToLower(rel)
			}
			protected := rel == config.FileName || rel == ".claude/settings.json" || rel == ".claude/settings.local.json" ||
				rel == ".omp" || rel == ".omp/extensions" || rel == ".omp/extensions/argos.ts" || rel == ".claude" ||
				rel == ".pi" || rel == ".pi/extensions" || rel == ".pi/extensions/argos.ts" ||
				rel == "opencode.json" || rel == "opencode.jsonc" || rel == ".opencode/opencode.json" || rel == ".opencode/opencode.jsonc"
			if settings.CheckContext {
				protected = protected || skills.Protect(rel, "argos") || skills.Protect(rel, "argos-reconcile")
			}
			for _, rule := range settings.Require {
				for _, name := range rule.Skills {
					protected = protected || skills.Protect(rel, name)
				}
			}
			if protected {
				return []policy.Finding{{Outcome: policy.Deny, Rule: "self-defense", Reason: "Only the user changes protected agent rules, hooks and required skills.", Detail: rel}}
			}
		} else if skills.Document(rel) != "" {
			// A rule covering ** must never prevent the prerequisite read.
			return nil
		}
		for i := range settings.Require {
			rule := &settings.Require[i]
			if !slices.Contains(rule.On, action) || !rule.FileSet.Match(rel) {
				continue
			}
			for _, name := range rule.Skills {
				idx := slices.IndexFunc(*needs, func(r requirement) bool { return r.name == name && r.root == root })
				if idx < 0 {
					*needs = append(*needs, requirement{root: root, name: name, rule: rule, settings: settings, action: action, path: rel})
				} else if r := &(*needs)[idx]; r.path != rel || r.action != action {
					r.moreTargets = true
				}
			}
		}
		return nil
	}
}

// Only evidence for this session is retained, never the text of a skill or
// tool result. A subagent shares the user's orders but not the parent's reads.
type proof struct {
	Digest    string    `json:"digest"`
	Read      time.Time `json:"read"`
	Uses      int       `json:"uses,omitempty"`
	Compacted bool      `json:"compacted,omitempty"`
}

type proofs map[string]proof

func proofKey(root, agent, name string) string {
	// The read event resolves Windows 8.3 names; an edit may use either
	// spelling for the same project.
	if filepath.Separator == '\\' {
		if real, err := filepath.EvalSymlinks(root); err == nil {
			root = real
		}
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(root+"\x00"+agent+"\x00"+name)))
}

// Hook processes can overlap. Lock a stable handle, not the file replaced by
// save, so concurrent reads and use limits cannot lose each other's updates.
func (s Store) withProofs(id string, create bool, update func(proofs) bool) error {
	if _, err := s.session(id); err != nil {
		return err
	}
	dir := filepath.Join(s.Dir, "skills")
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	lock, err := lockProofs(dir)
	if !create && errors.Is(err, os.ErrNotExist) {
		update(nil)
		return nil
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	file := filepath.Join(dir, id+".json")
	all, err := load[proofs](file)
	if err != nil {
		return err
	}
	if create && all == nil {
		all = make(proofs)
	}
	if !update(all) {
		return nil
	}
	if len(all) == 0 {
		return os.Remove(file)
	}
	return save(file, all)
}

func (s Store) endSkills(event Event) error {
	return s.withProofs(event.Session, false, func(all proofs) bool {
		if len(all) == 0 {
			return false
		}
		if event.Name == "SessionEnd" {
			clear(all)
		} else {
			for key, p := range all {
				p.Compacted = true
				all[key] = p
			}
		}
		return true
	})
}

type skillProblem struct {
	summary  string
	guidance string
}

func (s Store) checkSkills(ctx context.Context, event Event, needs requirements) ([]policy.Finding, []string) {
	var issues []policy.Finding
	var guidance []string
	// Inspect the project once per action and outside the session lock.
	contextIssues := make(map[string]skillProblem)
	for _, r := range needs {
		if !r.settings.CheckContext || r.name != "argos" && r.name != "argos-reconcile" {
			continue
		}
		if _, seen := contextIssues[r.root]; seen {
			continue
		}
		state, err := skills.ContextState(ctx, r.root, nil)
		switch {
		case err != nil:
			contextIssues[r.root] = skillProblem{"Argos could not check the project context.", "Run argos docs status and ask the user to resolve the error."}
		// The agent's own edits make the scan stale, and only the user can
		// refresh it. Asking about each action would not make it current.
		case state != skills.Current && r.settings.OnMissing == "deny":
			contextIssues[r.root] = skillProblem{"Project context is missing or stale.", "Run argos docs status. Ask the user to refresh it with argos skill update --scan, then reread the required skill."}
		default:
			contextIssues[r.root] = skillProblem{}
		}
	}
	err := s.withProofs(event.Session, false, func(all proofs) bool {
		var spend []string
		changed := false
		for _, r := range needs {
			key := proofKey(r.root, event.Agent, r.name)
			p, ok := all[key]
			doc, err := skills.Find(r.root, r.name)
			age := time.Since(p.Read)
			maxAge, maxUses := r.settings.MaxAge.Duration, r.settings.MaxUses
			var problem skillProblem
			if r.name == "argos" || r.name == "argos-reconcile" {
				problem = contextIssues[r.root]
			}
			if problem.summary == "" && err == nil && ok && p.Digest == doc.Digest && (!p.Compacted || r.settings.OnCompact == "off") &&
				age >= 0 && (maxAge == 0 || age < maxAge) && (maxUses == 0 || p.Uses < maxUses) {
				if maxUses > 0 {
					spend = append(spend, key)
				}
				continue
			}
			if ok {
				delete(all, key)
				changed = true
			}
			// Nobody can read a guide that was never generated in this checkout.
			if problem.summary == "" && errors.Is(err, os.ErrNotExist) && r.settings.OnMissing != "deny" &&
				(r.name == "argos" || r.name == "argos-reconcile") {
				continue
			}
			switch {
			case problem.summary != "":
				problem.summary = "Skill " + r.name + ": " + problem.summary
			case err != nil:
				problem = skillProblem{"Project skill " + r.name + " is missing or invalid.", "Run argos doctor and ask the user to restore the skill before retrying."}
			default:
				problem = skillProblem{"No current full read of " + doc.Path + " is recorded for this agent.",
					"Read the entire " + doc.Path + " with the Read tool in this session before the next matching action."}
			}
			issue := policy.Finding{Rule: "skill/" + r.rule.Name, Outcome: policy.Ask}
			if r.settings.OnMissing == "deny" {
				issue.Outcome = policy.Deny
				issue.Reason = problem.summary + " " + problem.guidance
				issue.Detail = check.Clean(r.rule.Message)
			} else {
				target := fmt.Sprintf("%s %q", r.action, brief(r.path))
				if r.moreTargets {
					target += " and access other targets"
				}
				issue.Reason = "The agent wants to " + target + ". " + problem.summary + " Approval covers only this action and does not count as a read."
				// Antigravity has just one reason. Claude treats additionalContext
				// as a system reminder, so never include project prose there.
				if len(guidance) < 4 && event.Adapter != "antigravity" {
					hint := issue.Rule + " (" + r.name + "): " + lang.Text(problem.guidance)
					if r.rule.Message != "" && (event.Adapter == "omp" || event.Adapter == "pi" || event.Adapter == "opencode") {
						hint += fmt.Sprintf(" Project note: %q", brief(r.rule.Message))
					}
					guidance = append(guidance, hint)
				}
			}
			issues = append(issues, issue)
		}
		if len(issues) != 0 {
			return changed
		}
		for _, key := range spend {
			p := all[key]
			p.Uses++
			all[key] = p
		}
		return len(spend) > 0
	})
	if err != nil {
		return []policy.Finding{{Outcome: policy.Deny, Rule: "skill", Reason: "Cannot verify this session's skill reads. Ask the user to check the Argos state directory."}}, nil
	}
	return issues, guidance
}

// A request, a tool name or a successful Skill status alone cannot identify
// which version of the instructions the agent received. Compare the result.
func (s Store) recordSkill(event Event) error {
	if event.Failed || len(event.Result) == 0 || !filepath.IsAbs(event.Cwd) {
		return nil
	}
	var input struct {
		File  string `json:"file_path"`
		Path  string `json:"path"`
		Skill string `json:"skill"`
	}
	if json.Unmarshal(event.Input, &input) != nil {
		return nil
	}
	var root, name string
	switch strings.ToLower(event.Tool) {
	case "read":
		path := input.File
		if path == "" {
			path = input.Path
		}
		if filepath.Base(path) != "SKILL.md" {
			return nil
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(event.Cwd, path)
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil
		}
		root = real
		for range 4 { // .agents/skills/<name>/SKILL.md
			root = filepath.Dir(root)
		}
		rel, err := filepath.Rel(root, real)
		if err != nil {
			return nil
		}
		name = skills.Document(filepath.ToSlash(rel))
	case "skill":
		name = input.Skill
		var err error
		root, err = filepath.EvalSymlinks(event.Cwd)
		if err != nil {
			return nil
		}
		for {
			if _, err := os.Lstat(filepath.Join(root, ".git")); err == nil {
				break
			}
			if filepath.Dir(root) == root {
				return nil
			}
			root = filepath.Dir(root)
		}
	default:
		return nil
	}
	if !config.ValidSkillName(name) {
		return nil
	}
	var result struct {
		Content string
		File    struct{ Content string }
		Error   json.RawMessage
		Failed  bool `json:"is_error"`
		Success *bool
	}
	if json.Unmarshal(event.Result, &result) != nil || result.Failed || len(result.Error) > 0 || result.Success != nil && !*result.Success {
		return nil
	}
	text := result.Content
	if text == "" {
		text = result.File.Content
	}
	if text == "" {
		return nil
	}
	c, err := config.Load(filepath.Join(root, config.FileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if c.Guard == nil || c.Guard.Skills == nil || !c.Guard.Skills.Enabled ||
		!slices.ContainsFunc(c.Guard.Skills.Require, func(r config.RequireSkill) bool { return slices.Contains(r.Skills, name) }) {
		return nil
	}
	doc, err := skills.Find(root, name)
	if err != nil || skills.Digest([]byte(text)) != doc.Digest {
		return nil
	}
	return s.withProofs(event.Session, true, func(all proofs) bool {
		all[proofKey(root, event.Agent, name)] = proof{Digest: doc.Digest, Read: time.Now()}
		return true
	})
}
