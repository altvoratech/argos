package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"github.com/altvoratech/argos/internal/lang"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/repo"
	"github.com/altvoratech/argos/internal/verify"
)

func runVerify(flags *flag.FlagSet, args []string) error {
	var o options
	flags.StringVar(&o.file, "config", "", "")
	flags.BoolVar(&o.json, "json", false, "")
	staged := flags.Bool("staged", false, "")
	push := flags.Bool("push", false, "")
	message := flags.String("message", "", "")
	revs := flags.String("range", "", "")
	all := flags.Bool("all", false, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	chosen := 0
	for _, set := range []bool{*staged, *push, *message != "", *revs != "", *all} {
		if set {
			chosen++
		}
	}
	if chosen > 1 {
		return errors.New("use only one of --staged, --message, --push, --range and --all")
	}
	c, err := o.load()
	if err != nil {
		return err
	}
	if c.Verify == nil {
		return config.ErrNoRules
	}
	rules := *c.Verify
	names, only := verify.Names(rules), flags.Args()
	for _, w := range only {
		if !slices.ContainsFunc(names, func(name string) bool { return matches(name, w) }) {
			return fmt.Errorf("no rule named %q. There are: %s", w, strings.Join(names, ", "))
		}
	}
	// Where a variable points to depends on what is about to run, not on the commit.
	want := func(name string) bool {
		if len(only) == 0 {
			return !strings.HasPrefix(name, "target/")
		}
		return slices.ContainsFunc(only, func(w string) bool { return matches(name, w) })
	}
	names = slices.DeleteFunc(names, func(name string) bool { return !want(name) })

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	findings := verify.Targets(rules, want)
	event := "commit"
	if slices.ContainsFunc(names, func(name string) bool { return !strings.HasPrefix(name, "target/") }) {
		git, err := repository(ctx, c.Path)
		if err != nil {
			return err
		}
		var changes []repo.Change
		spans := make([]repo.Span, 1)
		switch {
		case *push:
			event = "push"
			if info, err := os.Stdin.Stat(); err != nil || info.Mode()&os.ModeCharDevice != 0 {
				return errors.New("--push reads what Git sends to a pre-push hook. To check commits by hand, use --range")
			}
			changes, spans, err = git.Push(ctx, os.Stdin)
		case *revs != "":
			event = "range"
			changes, spans[0], err = git.Range(ctx, *revs)
		case *all:
			event = ""
			changes = make([]repo.Change, 1)
			changes[0], err = git.All(ctx)
		default:
			spans[0].Base = git.Head(ctx)
			var index repo.Change
			if index, err = git.Index(ctx); err == nil && *message != "" {
				var text []byte
				text, err = os.ReadFile(*message)
				index.Message = string(text)
			}
			changes = []repo.Change{index}
		}
		if err != nil {
			return err
		}
		found, err := verify.Static(rules, want, changes)
		if err != nil {
			return err
		}
		findings = append(findings, found...)
		for _, span := range spans {
			if found, err = verify.Structure(ctx, rules, want, git, span, changes); err != nil {
				return err
			}
			findings = append(findings, found...)
		}
		commands := verify.Commands(rules, want, event, changes)
		if len(findings) > 0 && len(commands) > 0 {
			fmt.Fprintln(os.Stderr, lang.T("Commands were not run because of the problems found."))
			commands = nil
		}
		for _, command := range commands {
			fmt.Fprintf(os.Stderr, lang.T("running %s\n"), command.Title())
			if f, output := verify.Run(ctx, git.Dir, command); f != nil {
				fmt.Fprintln(os.Stderr, output)
				findings = append(findings, *f)
			}
		}
	}
	if ctx.Err() != nil {
		return errors.New("interrupted")
	}
	if o.json {
		if findings == nil {
			findings = []verify.Finding{}
		}
		if err := writeJSON(os.Stdout, map[string]any{"project": c.Name, "ok": len(findings) == 0, "rules": names, "findings": findings}, "  "); err != nil {
			return err
		}
	} else {
		for _, f := range findings {
			fmt.Printf("✗ %s\n", describe(f))
		}
		if len(findings) == 0 {
			fmt.Printf(lang.T("✓ verified: %s\n"), strings.Join(names, ", "))
		}
	}
	if len(findings) > 0 {
		return Status(check.Critical)
	}
	return nil
}

// repository refuses the configuration of another place: its rules are not about this code.
func repository(ctx context.Context, configuration string) (repo.Git, error) {
	git, err := repo.Open(ctx, ".")
	if err != nil {
		return git, err
	}
	top, err := filepath.EvalSymlinks(git.Dir)
	if err != nil {
		return git, err
	}
	file, err := filepath.Abs(configuration)
	if err == nil {
		file, err = filepath.EvalSymlinks(file)
	}
	if err != nil {
		return git, err
	}
	if rel, err := filepath.Rel(top, file); err != nil || !filepath.IsLocal(rel) {
		return git, fmt.Errorf("%s is not in this repository. Create one with: argos init", config.FileName)
	}
	return git, nil
}

func describe(f verify.Finding) string {
	text := f.Rule
	if f.File != "" {
		text += "  " + check.Clean(f.File)
		if f.Line > 0 {
			text += fmt.Sprintf(":%d", f.Line)
		}
	}
	if f.Commit != "" {
		text += fmt.Sprintf("  (commit %.10s)", f.Commit)
	}
	return text + "\n    " + lang.Text(check.Clean(f.Message))
}
