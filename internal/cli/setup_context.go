package cli

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/docscan"
	"github.com/altvoratech/argos/internal/setup"
	"github.com/altvoratech/argos/internal/skills"
)

// Choosing context generates both guides. Checking reads and running the
// installed scanner are independent, never implied by guide generation.
func (s *projectSetup) configureContext(p *prompts, source []string) {
	s.scan = true
	fmt.Println("Project context — generate argos, argos-reconcile and four references. No agent is connected by this choice.")
	s.enrich = p.yes("Run the installed Souei after confirmation for this scan only? Use only in a trusted project.", false)
	settings := &config.Skills{OnMissing: "ask"}
	if s.config.Guard != nil && s.config.Guard.Skills != nil {
		settings = s.config.Guard.Skills
	}
	var existing []string
	var hasArgos, hasDocs, custom bool
	for _, rule := range settings.Require {
		guide := slices.Contains(rule.Skills, "argos")
		reconcile := slices.Contains(rule.Skills, "argos-reconcile")
		hasArgos = hasArgos || guide || reconcile
		if rule.Name == "argos" {
			custom = !slices.Equal(rule.Skills, []string{"argos"}) || !slices.Equal(rule.On, []string{"write"})
			existing = rule.Files
		}
		if rule.Name == "documentation" || guide && reconcile && slices.Contains(rule.On, "write") &&
			slices.Contains(rule.Files, "*.md") && slices.Contains(rule.Files, "*.mdx") {
			hasDocs = true
		}
	}
	if source != nil && !custom && p.yes("Configure the Argos guide requirement for source writes?", false) {
		s.opts.Files = p.scope(source, existing)
	}
	if hasDocs {
		fmt.Println("Keeping the existing documentation rule. No rule will be replaced.")
	} else {
		s.opts.Documentation = p.yes("Require both skills before writing Markdown (*.md, *.mdx)?", false)
	}
	if p.err != nil || s.opts.Files == nil && !s.opts.Documentation && !hasArgos {
		return
	}
	if !settings.Enabled {
		if !p.yes("Enable skill checks for all configured rules?", false) {
			if s.opts.Files != nil || s.opts.Documentation {
				fmt.Println("Rules will be saved but inactive. No skill checks enabled.")
			}
			return
		}
		enabled := true
		s.opts.Enabled = &enabled
	}
	mode := p.choose("Missing read for any skill: 1 ask me / 2 deny until read", settings.OnMissing, "ask", "deny")
	if mode != settings.OnMissing || s.opts.Enabled != nil {
		s.opts.OnMissing = mode
	}
	if check := p.yes("Require current context for matching Argos skills? Document and path changes require a new scan.", settings.CheckContext); check != settings.CheckContext {
		s.opts.CheckContext = &check
	}
}

func contextPreview(enrich bool) string {
	text := "Scan this project and write " + skills.GeneratedPath + ", its four references and " + skills.ReconcilePath
	if enrich {
		return text + " (run installed Souei and read saved history)"
	}
	return text + " (without Souei)"
}

// Project the other writes in this same plan into the path inventory. Setup
// only writes configuration, hooks, CI and agent settings, never input docs.
func planScan(plan *setup.Plan, root string, c *config.Config, enrich bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	r, err := docscan.Analyze(ctx, root, "", c.Verify, enrich)
	if err != nil {
		return err
	}
	for name, write := range plan.Pending() {
		if !docscan.SafePath(name) {
			continue
		}
		i, present := slices.BinarySearch(r.Paths, name)
		if write && !present && (!r.Git || !setup.Ignored(root, name)) {
			r.Paths = slices.Insert(r.Paths, i, name)
			if r.Git {
				r.Untracked = append(r.Untracked, name)
			}
		} else if !write && present {
			r.Paths = slices.Delete(r.Paths, i, i+1)
		}
	}
	return skills.PlanContext(plan, c, r, "")
}
