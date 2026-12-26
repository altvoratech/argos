package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/repo"
	"github.com/altvoratech/argos/internal/session"
)

func runRequests(flags *flag.FlagSet, args []string) error {
	var o options
	flags.BoolVar(&o.json, "json", false, "")
	full := flags.Bool("full", false, "")
	alerts := flags.Bool("alerts", false, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	if git, err := repo.Open(context.Background(), dir); err == nil {
		dir = git.Dir
	}
	all, err := session.Requests(dir)
	if err != nil {
		return err
	}
	if len(all) == 0 {
		return fmt.Errorf("no session of %s was found", dir)
	}
	total := len(all)
	words := flags.Args()
	all = slices.DeleteFunc(all, func(r session.Request) bool {
		text := strings.ToLower(r.Text)
		return *alerts && !r.Disobeyed && !r.Suspect && r.Open == "" && r.Damaged == 0 ||
			len(words) > 0 && !slices.ContainsFunc(words, func(w string) bool { return strings.Contains(text, strings.ToLower(w)) })
	})
	if o.json {
		return writeJSON(os.Stdout, all, "  ")
	}
	for _, r := range all {
		fmt.Printf("%s  %s · %s · session %.8s\n", r.Time.Local().Format("2006-01-02 15:04"), r.Agent, strings.Join(r.Models, ", "), r.Session)
		text := strings.Join(strings.Fields(r.Text), " ")
		if limit := 280; !*full && len([]rune(text)) > limit {
			text = string([]rune(text)[:limit]) + "…"
		}
		fmt.Println("  " + check.Clean(text))
		done := fmt.Sprintf("%d files edited, %d commands that seem to write, %d with git commit", len(r.Changed), r.Writes, r.Commits)
		if r.Compactions > 0 {
			done += fmt.Sprintf(", %d compactions", r.Compactions)
		}
		fmt.Println("  → " + done)
		if r.Disobeyed {
			fmt.Println("  ! It asks for no changes, and there were some: " + check.Clean(strings.Join(r.Changed, ", ")))
		}
		if r.Suspect {
			fmt.Println("  ! It asks for no changes, and some commands seem to write. Review the session")
		}
		if r.Open != "" {
			fmt.Println("  ! The session ended with this question unanswered: " + check.Clean(strings.Join(strings.Fields(r.Open), " ")))
		}
		if r.Damaged > 0 {
			fmt.Printf("  ! %d damaged lines of this session could not be read. Something may be missing\n", r.Damaged)
		}
		fmt.Println()
	}
	fmt.Printf("%d of %d requests\n", len(all), total)
	return nil
}
