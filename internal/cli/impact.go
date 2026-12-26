package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/souei"
)

// impact is what a change touches, directly or through other files.
type impact struct {
	Changed []string     `json:"changed"`
	Pages   []string     `json:"pages"`
	Areas   []areaImpact `json:"areas"`
}

type areaImpact struct {
	Name string `json:"name"`
	// Changed has the changed files that belong to the area.
	Changed []string `json:"changed"`
	// Uses is a path from a changed file to the area, and UsedBy one from the area to a
	// changed file. Both go from who depends to what it depends on.
	Uses   []string `json:"uses"`
	UsedBy []string `json:"used_by"`
}

func runImpact(flags *flag.FlagSet, args []string) error {
	var o options
	flags.StringVar(&o.file, "config", "", "")
	flags.BoolVar(&o.json, "json", false, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	c, err := o.load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	git, err := repository(ctx, c.Path)
	if err != nil {
		return err
	}
	changed := flags.Args()
	if len(changed) == 0 {
		if changed, err = git.Changed(ctx); err != nil {
			return err
		}
	}
	program, err := souei.Find(git.Dir)
	if err != nil {
		return err
	}
	m, err := souei.Scan(ctx, program, git.Dir, false)
	if err != nil {
		return err
	}
	if len(flags.Args()) > 0 {
		for _, file := range changed {
			if m.Files[file] == nil {
				return fmt.Errorf("%s is not in the map. Use the path from the root of the repository", file)
			}
		}
	}
	result := measure(c.Area, m, changed)
	if o.json {
		return writeJSON(os.Stdout, result, "  ")
	}
	printImpact(result)
	return nil
}

func measure(areas []config.Area, m *souei.Map, changed []string) impact {
	slices.Sort(changed)
	changed = slices.Compact(changed)
	result := impact{Changed: changed, Pages: []string{}, Areas: []areaImpact{}}
	pages := map[string]bool{}
	for _, file := range changed {
		reached := m.Reach(file, true)
		reached[file] = true
		for name := range reached {
			if f := m.Files[name]; f != nil && f.Role == "route-page" {
				pages[name] = true
			}
		}
	}
	for page := range pages {
		result.Pages = append(result.Pages, page)
	}
	slices.Sort(result.Pages)

	for _, area := range areas {
		// Tests use everything and say nothing about the application.
		inside := func(name string) bool {
			f := m.Files[name]
			return area.FileSet.Match(name) && f != nil && f.Role != "test"
		}
		a := areaImpact{Name: area.Name, Changed: []string{}, Uses: []string{}, UsedBy: []string{}}
		for _, file := range changed {
			if area.FileSet.Match(file) {
				a.Changed = append(a.Changed, file)
				continue
			}
			if f := m.Files[file]; f == nil || f.Role == "test" {
				continue
			}
			if steps := m.Connection(file, false, inside); steps != nil && (len(a.Uses) == 0 || len(steps) < len(a.Uses)) {
				a.Uses = steps
			}
			if steps := m.Connection(file, true, inside); steps != nil && (len(a.UsedBy) == 0 || len(steps) < len(a.UsedBy)) {
				slices.Reverse(steps)
				a.UsedBy = steps
			}
		}
		result.Areas = append(result.Areas, a)
	}
	return result
}

func printImpact(r impact) {
	list := func(title string, files []string) {
		fmt.Printf("%s (%d)\n", title, len(files))
		for _, file := range files {
			fmt.Println("  " + check.Clean(file))
		}
	}
	if len(r.Changed) == 0 {
		fmt.Println("Nothing changed since the last commit.")
		return
	}
	list("Changed files", r.Changed)
	list("Pages affected", r.Pages)
	path := func(steps []string) string { return check.Clean(strings.Join(steps, " → ")) }
	for _, a := range r.Areas {
		switch {
		case len(a.Changed) > 0:
			list("Area "+a.Name+": changed", a.Changed)
		case len(a.Uses)+len(a.UsedBy) == 0:
			fmt.Printf("Area %s: not touched\n", a.Name)
		default:
			fmt.Printf("Area %s: not changed, but connected\n", a.Name)
		}
		if len(a.Uses) > 0 {
			fmt.Println("  depends on it: " + path(a.Uses))
		}
		if len(a.UsedBy) > 0 {
			fmt.Println("  it depends on the change: " + path(a.UsedBy))
		}
	}
}
