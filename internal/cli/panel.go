package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/guard"
	"github.com/altvoratech/argos/internal/lang"
	"github.com/altvoratech/argos/internal/setup"
	"github.com/altvoratech/argos/internal/verify"
)

// panel answers argos without a command: what is on, and the next command. It only reads,
// and leaves the slow inspection of the project to argos project.
func panel() error {
	fmt.Println("Argos", Version)
	root, err := skillRoot(true)
	if err != nil {
		return err
	}
	next := "argos check"
	if inProject(root) {
		next = projectPanel(root)
	} else if !diskPanel() {
		next = "argos init --user"
	}
	fmt.Println()
	fmt.Printf(lang.T("Next: %s\n"), next)
	others := slices.DeleteFunc([]string{"argos project", "argos user", "argos check", "argos help"}, func(c string) bool { return c == next })
	fmt.Printf(lang.T("See also: %s\n"), strings.Join(others, "  |  "))
	return nil
}

func inProject(root string) bool {
	if isHome(root) {
		return false
	}
	for _, name := range []string{config.FileName, ".git"} {
		if _, err := os.Lstat(filepath.Join(root, name)); err == nil {
			return true
		}
	}
	return false
}

// projectPanel returns the command that solves the first thing missing.
func projectPanel(root string) string {
	fmt.Printf(lang.T("Project: %s\n"), check.Clean(root))
	next := "argos project verify"
	suggest := func(command string) {
		if next == "argos project verify" {
			next = command
		}
	}
	c, err := config.Load(filepath.Join(root, config.FileName))
	switch {
	case errors.Is(err, os.ErrNotExist):
		fmt.Println("  " + lang.T("Rules: none yet"))
		suggest("argos project setup")
	case err != nil:
		fmt.Println("  " + lang.T("Rules: argos.toml has an error"))
		suggest("argos project validate")
	case c.Verify == nil:
		fmt.Println("  " + lang.T("Rules: none yet"))
		suggest("argos project setup")
	default:
		fmt.Printf("  "+lang.T("Rules: %d Git checks\n"), len(verify.Names(*c.Verify)))
	}
	if _, err := os.Lstat(filepath.Join(root, ".git")); err == nil {
		hooks, err := setup.GitHooks(root)
		// A custom hook may already run Argos, so only a missing one needs the setup.
		missing := slices.ContainsFunc(hooks, func(h string) bool {
			return strings.HasSuffix(h, ": missing") || strings.HasSuffix(h, ": not executable")
		})
		switch {
		case err != nil:
			fmt.Println("  " + lang.T("Git hooks: cannot be inspected"))
		case missing:
			fmt.Println("  " + lang.T("Git hooks: not all installed"))
			suggest("argos project setup hooks")
		default:
			fmt.Println("  " + lang.T("Git hooks: on"))
		}
	}
	if !agentsPanel(root) {
		suggest("argos user setup")
	}
	return next
}

func agentsPanel(root string) bool {
	var connected []string
	for _, a := range agentChoices {
		if userHook(a.id) || root != "" && doctorHook(a.id, filepath.Join(root, guard.ConnectionFile(a.id, false))) {
			connected = append(connected, a.name)
		}
	}
	if len(connected) == 0 {
		fmt.Println("  " + lang.T("Agents: none connected"))
		return false
	}
	fmt.Printf("  "+lang.T("Agents: %s\n"), strings.Join(connected, ", "))
	return true
}

// diskPanel measures only the disks of the user configuration: they answer at once.
func diskPanel() bool {
	configured := false
	c, err := config.Load(userMonitoringConfig())
	switch {
	case errors.Is(err, os.ErrNotExist):
		fmt.Println("  " + lang.T("Disk: not monitored"))
	case err != nil:
		configured = true
		fmt.Println("  " + lang.T("Disk: argos.toml has an error"))
	default:
		configured = true
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		list, err := sensors(c, []string{"disk"})
		if err != nil {
			fmt.Println("  " + lang.T("Disk: not monitored"))
		}
		for _, s := range list {
			r := s.Check(ctx)
			fmt.Printf("%s "+lang.T("Disk: %v\n"), marks[r.Level], lang.Text(r.Message))
		}
	}
	agentsPanel("")
	return configured
}
