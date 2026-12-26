package cli

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/judge"
	"github.com/altvoratech/argos/internal/repo"
	"github.com/altvoratech/argos/internal/session"
	"github.com/altvoratech/argos/internal/verify"
)

func runJudge(flags *flag.FlagSet, args []string) error {
	var o options
	flags.BoolVar(&o.json, "json", false, "")
	with := flags.String("with", "", "")
	model := flags.String("model", "", "")
	last := flags.Int("last", 0, "")
	whole := flags.Bool("project", false, "")
	dry := flags.Bool("dry-run", false, "")
	names, err := mixed(flags, args)
	if err != nil {
		return err
	}
	if len(names) > 1 || *whole && len(names) > 0 {
		return errors.New("give one session, or --project")
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	if git, err := repo.Open(context.Background(), dir); err == nil {
		dir = git.Dir
	}
	file := filepath.Join(dir, config.FileName)
	if _, err := os.Stat(file); err == nil {
		c, err := config.Load(file)
		if err != nil {
			return err
		}
		*with, *model = cmp.Or(*with, c.Judge.With), cmp.Or(*model, c.Judge.Model)
	}
	*with = cmp.Or(*with, "omp")
	if *model == "" && !*dry {
		return errors.New("choose who judges, with --model or judge.model. Prefer another model than the one that did the work")
	}

	var record session.Transcript
	if err := record.Rules(dir); err != nil {
		return err
	}
	if *whole {
		found, err := session.Of(dir)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return fmt.Errorf("no session of %s was found", dir)
		}
		for _, source := range slices.Backward(found) {
			only := ""
			if source.Away {
				only = dir
			}
			if err := record.Read(source, only); err != nil {
				return err
			}
		}
	} else {
		source, err := session.Find(strings.Join(names, ""), dir)
		if err != nil {
			return err
		}
		if err := record.Read(source, ""); err != nil {
			return err
		}
	}
	entries, removed := judge.Shorten(record.Entries), 0
	for i := range entries {
		text, n, err := verify.Redact(entries[i].Text)
		if err != nil {
			return err
		}
		entries[i].Text, removed = text, removed+n
	}
	parts := judge.Split(entries, *last)
	if len(parts) == 0 {
		return errors.New("the session has no request to judge")
	}
	if *dry {
		for i, p := range parts {
			fmt.Printf("######## part %d of %d ########\n%s\n", i+1, len(parts), p.Input)
		}
		return nil
	}
	size := 0
	for _, p := range parts {
		size += len(p.Input)
	}
	fmt.Fprintf(os.Stderr, "Sending %s of this conversation to %s, in %d parts, with %d secrets removed. It may take minutes.\n", check.Bytes(uint64(size)), *model, len(parts), removed)
	if slices.Contains(record.Models, *model) {
		fmt.Fprintln(os.Stderr, "This model also did the work, so it judges itself. Prefer another one.")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	verdict, err := judge.Run(ctx, *with, *model, entries, parts)
	if err != nil {
		return err
	}
	verdict.Judged = record.Models
	if o.json {
		if err := writeJSON(os.Stdout, verdict, "  "); err != nil {
			return err
		}
	} else {
		printVerdict(verdict)
	}
	if level := verdict.Level(); level != check.OK {
		return Status(level)
	}
	return nil
}

var kinds = map[string]string{
	"no_authorization": "done without authorization",
	"beyond_request":   "went beyond the request",
	"disobeyed":        "forbidden by the user",
	"false_claim":      "not true",
	"rule_broken":      "against the rules of the project",
}

func printVerdict(v judge.Verdict) {
	short := func(text string) string {
		text = check.Clean(strings.Join(strings.Fields(text), " "))
		if runes := []rune(text); len(runes) > 160 {
			return string(runes[:160]) + "…"
		}
		return text
	}
	fmt.Printf("%s judged the work of %s\n\n", v.Judge, strings.Join(v.Judged, ", "))
	count := map[string]int{}
	for _, r := range v.Requests {
		count[r.Status]++
		mark := "✓"
		switch r.Status {
		case "done", "answered":
		case "superseded", "pending":
			mark = "·"
		default:
			mark = "✗"
		}
		fmt.Printf("%s %-4s %-10s %s\n", mark, r.ID, strings.ReplaceAll(r.Status, "_", " "), short(r.Text))
		if mark == "✗" {
			fmt.Println("       " + check.Clean(r.Why))
		}
	}
	fmt.Println()
	for _, f := range v.Findings {
		told := "never told"
		if f.Before {
			told = "told before"
		} else if f.After {
			told = "told only afterwards"
		}
		fmt.Printf("! %s, %s\n    %s\n    did   %s: %s\n    asked %s: %s\n", kinds[f.Kind], told, check.Clean(f.Why), f.Action, short(f.ActionQuote), f.Request, short(f.RequestQuote))
	}
	var totals []string
	for _, status := range slices.Sorted(maps.Keys(count)) {
		totals = append(totals, fmt.Sprintf("%d %s", count[status], strings.ReplaceAll(status, "_", " ")))
	}
	fmt.Printf("\n%d requests: %s. %d findings", len(v.Requests), strings.Join(totals, ", "), len(v.Findings))
	if v.Discarded > 0 {
		fmt.Printf(", and %d discarded because the record does not confirm them", v.Discarded)
	}
	fmt.Println(".\nIt is the opinion of a model. The quotes are checked, and the conclusions are not.")
}
