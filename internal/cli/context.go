package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/repo"
	"github.com/altvoratech/argos/internal/session"
)

// areaMemory says whether an agent still has a part of the project in its window.
type areaMemory struct {
	Name string `json:"name"`
	// Files is how many the area has, Opened how many the agent opened in the session and
	// Present how many are still in the window.
	Files   int        `json:"files"`
	Opened  int        `json:"opened"`
	Present int        `json:"present"`
	Last    *time.Time `json:"last"`
}

func runContext(flags *flag.FlagSet, args []string) error {
	var o options
	flags.StringVar(&o.file, "config", "", "")
	flags.BoolVar(&o.json, "json", false, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if len(flags.Args()) > 1 {
		return fmt.Errorf("give only one session")
	}
	ctx := context.Background()
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	if git, err := repo.Open(ctx, dir); err == nil {
		dir = git.Dir
	}
	origin, err := session.Find(flags.Arg(0), dir)
	if err != nil {
		return err
	}
	file := origin.File
	where, err := session.Folder(file)
	if err != nil {
		return err
	}
	// The project may have moved or not use Git. The numbers of the window do not need it.
	var files []string
	if git, err := repo.Open(ctx, where); err == nil {
		if files, err = git.Paths(ctx, ""); err != nil {
			return err
		}
	}
	if o.file == "" {
		if own := filepath.Join(where, config.FileName); exists(own) {
			o.file = own
		}
	}
	var areas []config.Area
	if o.file != "" {
		c, err := config.Load(o.file)
		if err != nil {
			return err
		}
		areas = c.Area
	}

	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	report, err := session.Measure(f, files)
	if err != nil {
		return err
	}
	memory := remember(areas, files, report)
	if o.json {
		return writeJSON(os.Stdout, struct {
			File string `json:"file"`
			*session.Report
			Areas []areaMemory `json:"areas"`
		}{file, report, memory}, "  ")
	}
	printContext(file, report, memory)
	return nil
}

func exists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}

func remember(areas []config.Area, files []string, r *session.Report) []areaMemory {
	memory := []areaMemory{}
	for _, area := range areas {
		m := areaMemory{Name: area.Name}
		for _, file := range files {
			if area.FileSet.Match(file) {
				m.Files++
			}
		}
		for _, f := range r.Files {
			if !area.FileSet.Match(f.Path) {
				continue
			}
			m.Opened++
			if f.Compactions == 0 {
				m.Present++
			}
			if m.Last == nil || f.Last.After(*m.Last) {
				m.Last = &f.Last
			}
		}
		memory = append(memory, m)
	}
	return memory
}

func printContext(file string, r *session.Report, areas []areaMemory) {
	clock := func(t time.Time) string { return t.Local().Format("01-02 15:04") }
	share := func(part, all int) string {
		if all == 0 {
			return "0%"
		}
		return fmt.Sprintf("%.0f%%", 100*float64(part)/float64(all))
	}
	fmt.Println(check.Clean(filepath.Base(file)))
	fmt.Printf("%s · %s to %s\n", strings.Join(r.Models, ", "), clock(r.Start), clock(r.End))
	fmt.Printf("%d requests, %d responses, %d compactions\n", r.Requests, r.Responses, len(r.Compactions))

	w := r.Window
	fmt.Printf("\nWindow, in tokens\n  now %s · average %s · peak %s · instructions and tools %s\n", thousands(w.Last), thousands(w.Average), thousands(w.Peak), thousands(w.Fixed))
	fmt.Printf("  sent in total %s (%s from the cache) · answers %s · $%.2f\n", thousands(r.Sent.Tokens), share(r.Sent.Cached, r.Sent.Tokens), thousands(r.Sent.Output), r.Sent.Cost)

	fmt.Println("\nBy size of the window")
	fmt.Printf("  %-13s %9s %13s %8s %14s\n", "", "responses", "per response", "failures", "first token")
	for i, b := range r.Bands {
		cost := 0.0
		if b.Responses > 0 {
			cost = b.Cost / float64(b.Responses)
		}
		name := fmt.Sprintf("%dk to %dk", b.From/1000, r.BandEnd(i)/1000)
		fmt.Printf("  %-13s %9d %13s %8s %13.1fs\n", name, b.Responses, fmt.Sprintf("$%.3f", cost), share(b.Failures, b.Calls), b.Wait)
	}

	fmt.Println("\nWhat filled it")
	fmt.Printf("  %-36s %6s %11s %12s %6s\n", "", "count", "size", "sent", "share")
	for i, s := range r.Sources {
		if i == 10 {
			break
		}
		fmt.Printf("  %-36s %6d %11s %12s %6s\n", check.Clean(s.Name), s.Count, thousands(s.Tokens), thousands(s.Sent), share(s.Sent, r.Sent.Tokens))
	}

	fmt.Println("\nMost expensive to keep")
	for _, c := range r.Largest {
		name := c.Tool
		if c.Target != "" {
			name += " " + c.Target
		}
		fmt.Printf("  %11s  %s tokens in %d responses · %s\n", thousands(c.Sent), thousands(c.Tokens), c.Carried, check.Clean(name))
	}

	if len(r.Compactions) > 0 {
		fmt.Println("\nCompactions")
		for _, c := range r.Compactions {
			again := fmt.Sprintf("%d files read again, %s tokens", c.Again, thousands(c.Tokens))
			if r.Reads == 0 {
				again = "what was read again is unknown, the agent reads files by commands"
			}
			fmt.Printf("  %s  %s → %s · %s\n", clock(c.Time), thousands(c.Before), thousands(c.After), again)
		}
	}
	fmt.Printf("\nRepeated\n  %d identical results with the first one still in the window, %s tokens\n", r.Repeated.Count, thousands(r.Repeated.Tokens))
	if len(r.Side) > 0 {
		fmt.Println("\nCalls of the agent program, not included above")
		for _, s := range r.Side {
			fmt.Printf("  %-22s %4d calls %11s tokens  $%.2f\n", check.Clean(s.Purpose), s.Count, thousands(s.Tokens), s.Cost)
		}
	}
	if len(areas) > 0 {
		fmt.Println("\nAreas of the project")
		for _, a := range areas {
			if a.Last == nil {
				fmt.Printf("  %s: never opened, of %d files\n", a.Name, a.Files)
				continue
			}
			fmt.Printf("  %s: %d of %d files opened, %d still in the window · last on %s\n", a.Name, a.Opened, a.Files, a.Present, clock(*a.Last))
		}
	}
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
