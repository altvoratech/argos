package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/docscan"
	"github.com/altvoratech/argos/internal/guard"
	"github.com/altvoratech/argos/internal/setup"
	"github.com/altvoratech/argos/internal/skills"
	"github.com/altvoratech/argos/internal/verify"
)

func runDocs(flags *flag.FlagSet, args []string) error {
	since := flags.String("since", "", "")
	enrich := flags.Bool("souei", false, "")
	names, err := mixed(flags, args)
	if err != nil {
		return err
	}
	if len(names) != 1 || !slices.Contains([]string{"scan", "status", "check", "report", "summary", "decide"}, names[0]) {
		return errors.New("use: argos docs scan|status|check|report|summary|decide")
	}
	action := names[0]
	root, err := skillRoot(action != "decide")
	if err != nil {
		return err
	}
	if action == "decide" {
		if flags.NFlag() != 0 {
			return errors.New("use argos docs decide without options")
		}
		p := prompts{input: bufio.NewScanner(os.Stdin)}
		note := p.line("Project decision (one line, no secrets; q cancels):")
		if p.err != nil {
			return p.err
		}
		if note == "" || !utf8.ValidString(note) || len(note) > 500 || strings.Contains(note, "``") ||
			strings.ContainsFunc(note, func(r rune) bool { return !unicode.IsPrint(r) }) {
			return errors.New("use a single decision of 1 to 500 bytes without control characters or double backticks")
		}
		if _, secrets, err := verify.Redact(note); err != nil || secrets != 0 {
			return errors.New("cannot confirm a secret-free decision; nothing changed")
		}
		return scanSkill(root, "", false, note)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	plan := setup.New(root)
	c, err := docsConfig(plan, root, false)
	if err != nil {
		return err
	}
	if *since == "" && (action == "summary" || action == "report") {
		*since, err = skills.LastRevision(plan)
		if err != nil {
			return err
		}
	}
	r, err := docscan.Analyze(ctx, root, *since, c.Verify, *enrich)
	if err != nil {
		return err
	}
	state, err := skills.ContextState(ctx, root, r)
	if err != nil {
		return err
	}
	counts := map[string]int{}
	for _, d := range r.Documents {
		counts[d.Kind]++
	}
	fmt.Printf("Documents: %d active, %d historical, %d generated. Project files: %d.\n", counts["active"], counts["historical"], counts["generated"], len(r.Paths))
	fmt.Printf("Missing required files: %d. Broken active references: %d. Review candidates: %d.\n", len(r.Missing), len(r.Broken), len(r.Review))
	fmt.Println("Project context:", projectContextHint(state, needsContext(c)))
	if action == "status" {
		if state == skills.NoContext && !needsContext(c) {
			fmt.Println("To configure project references: argos project setup skills (choose context)")
		}
		if state == skills.StaleContext || state == skills.NoContext && needsContext(c) {
			details, err := skills.ContextChanges(plan, r)
			if err != nil {
				return err
			}
			for _, detail := range details {
				fmt.Println(" ", check.Clean(detail))
			}
		}
	}
	if action == "scan" {
		for _, d := range r.Documents {
			fmt.Printf("%-10s %.12s  %s\n", d.Kind, d.Digest, check.Clean(d.Path))
		}
		fmt.Println("To review existing rules: argos project update. For new documentation rules: argos project setup docs")
	}
	if action == "summary" || action == "report" || *since != "" {
		printChanges(r, action == "summary")
	}
	if info := r.Souei; info != nil {
		fmt.Printf("Souei: %d files mapped, %d additional dependents.\n", info.Files, len(info.Affected))
		if len(info.History) == 0 {
			fmt.Println("No saved Souei scans available.")
		}
		for _, line := range info.History {
			fmt.Println(line)
		}
		if action == "report" {
			for _, name := range info.Affected {
				fmt.Println("Dependent:", check.Clean(name))
			}
		}
	}
	if action == "check" || action == "report" || action == "summary" {
		for _, path := range r.Missing {
			fmt.Println("Missing required file:", check.Clean(path))
		}
		printIssues("Missing", r.Broken)
		switch action {
		case "report":
			printIssues("Review", r.Review)
		case "summary":
			// Keep one lead per document. The report has every distinct target.
			seen := make(map[string]bool)
			for _, issue := range r.Review {
				if !seen[issue.Document] {
					printIssues("Review", []docscan.Issue{issue})
					seen[issue.Document] = true
				}
			}
		}
	}
	if action == "check" && (len(r.Broken)+len(r.Missing) > 0 || state == skills.StaleContext || state == skills.NoContext && needsContext(c)) {
		return Status(check.Warning)
	}
	return nil
}

func projectContextHint(state string, required bool) string {
	if state == skills.StaleContext || state == skills.NoContext && required {
		return state + "; run: argos project update"
	}
	return state
}

func needsContext(c *config.Config) bool {
	return c.Guard != nil && c.Guard.Skills != nil && c.Guard.Skills.Enabled && c.Guard.Skills.CheckContext
}

func printChanges(r *docscan.Report, brief bool) {
	if !r.Git {
		fmt.Println("No Git checkout; change history unavailable.")
		return
	}
	if r.Head == "" {
		fmt.Println("No commits yet.")
	} else {
		base := r.Base
		if base == "" {
			base = "empty tree"
		}
		fmt.Printf("Git: %.12s to %.12s (net changes)\n", base, r.Head)
	}
	for _, group := range r.Groups() {
		fmt.Printf("%s (%d):\n", group.Label, len(group.Paths))
		for i, path := range group.Paths {
			if brief && i == 10 {
				fmt.Printf("  + %d more; see argos docs report\n", len(group.Paths)-i)
				break
			}
			fmt.Println(" ", check.Clean(path))
		}
	}
}

func printIssues(label string, issues []docscan.Issue) {
	for _, issue := range issues {
		loc := check.Clean(issue.Document)
		if issue.Line > 0 {
			loc += fmt.Sprintf(":%d", issue.Line)
		}
		fmt.Printf("%s: %s (%s: %s)\n", label, loc, issue.Reason, check.Clean(issue.Target))
	}
}

func docsConfig(plan *setup.Plan, root string, required bool) (*config.Config, error) {
	data, err := plan.Read(config.FileName)
	if err != nil {
		return nil, err
	}
	if data == nil {
		if required {
			return nil, errors.New("no project argos.toml; run argos init first")
		}
		return &config.Config{}, nil
	}
	return config.Parse(filepath.Join(root, config.FileName), data)
}

func scanSkill(root, since string, enrich bool, decision string) error {
	plan := setup.New(root)
	c, err := docsConfig(plan, root, true)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var r *docscan.Report
	if decision == "" {
		r, err = docscan.Analyze(ctx, root, since, c.Verify, enrich)
	} else {
		r, err = docscan.Inputs(ctx, root)
	}
	if err != nil {
		return err
	}
	if err := skills.PlanContext(plan, c, r, decision); err != nil {
		return err
	}
	if decision != "" {
		question := fmt.Sprintf("Record this note in the project's Argos references?\nProject: %s\nDecision: %s", check.Clean(root), decision)
		if err := guard.Person("record", question); err != nil {
			return err
		}
	}
	if err := plan.Apply(); err != nil {
		return err
	}
	if decision != "" {
		fmt.Println("Decision recorded in .agents/skills/argos/references/decisions.md.")
		return nil
	}
	fmt.Printf("Project context saved: %s, references and argos-reconcile. %d documents, %d missing references.\n", skills.GeneratedPath, len(r.Documents), len(r.Broken))
	warnRoot(root, c, skills.GeneratedPath)
	return nil
}
