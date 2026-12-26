package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/guard"
	"github.com/altvoratech/argos/internal/setup"
)

var agentChoices = []struct{ id, name string }{
	{"claude", "Claude Code"}, {"omp", "Oh My Pi"}, {"pi", "Pi"},
}

func agentStatus(agent string) string {
	if _, err := exec.LookPath(agent); err == nil {
		return "on PATH"
	}
	return "not on PATH"
}

func isHome(root string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	a, err := os.Stat(home)
	if err != nil {
		return false
	}
	b, err := os.Stat(root)
	return err == nil && os.SameFile(a, b)
}

func projectAgentCheck(root, agent string) error {
	if isHome(root) {
		return errors.New("refusing to install project integrations in your home directory; use a separate checkout")
	}
	if userHook(agent) {
		return fmt.Errorf("%s already has a user hook; no project hook is needed. Review with argos doctor --user", agent)
	}
	return nil
}

func runUninstall(flags *flag.FlagSet, args []string) error {
	user := flags.Bool("user", false, "")
	project := flags.Bool("project", false, "")
	names, err := mixed(flags, args)
	if err != nil {
		return err
	}
	if *user == *project || len(names) > 1 {
		return errors.New("choose one scope: argos uninstall --user|--project [claude|omp|pi]")
	}
	return manageAgents(*user, true, names)
}

// User setup never calls project setup or loads project configuration. The
// current checkout is inspected only for overlapping agent connections.
func manageAgents(user, remove bool, names []string) error {
	if len(names) > 0 && guard.ConnectionFile(names[0], user) == "" {
		return errors.New("choose claude, omp or pi")
	}
	var root string
	var plan *setup.Plan
	var err error
	if user {
		root, err = os.UserHomeDir()
		if err != nil || !filepath.IsAbs(root) || root == "/" {
			return errors.New("cannot determine a safe home directory")
		}
		plan = setup.NewUser(root)
		fmt.Println("Argos — USER scope: all projects for this account, including projects without argos.toml.")
		fmt.Println("No project files or Git hooks will change. Other checkouts are not scanned for duplicates.")
	} else {
		root, err = projectRoot()
		if err != nil || isHome(root) {
			return errors.New("choose a Git checkout separate from your home directory")
		}
		plan = setup.New(root)
		fmt.Println("Argos — PROJECT scope:", check.Clean(root))
	}
	verb := "Install or update"
	if remove {
		verb = "Remove"
		fmt.Println("Only matching Argos integrations will be removed. This does not uninstall the CLI.")
	}
	p := &prompts{input: bufio.NewScanner(os.Stdin)}
	if len(names) == 0 {
		fmt.Println("Enter skips an agent. Type q to cancel.")
		for _, a := range agentChoices {
			status := agentStatus(a.id)
			if doctorHook(a.id, filepath.Join(root, guard.ConnectionFile(a.id, user))) {
				status += ", Argos hook detected"
			}
			if p.yes(fmt.Sprintf("%s Argos for %s (%s)?", verb, a.name, status), false) {
				names = append(names, a.id)
			}
			if p.err != nil {
				return endPrompt(p.err)
			}
		}
	}
	if len(names) == 0 {
		fmt.Println("No agents selected. No changes made.")
		return nil
	}
	if user && !remove {
		project := doctorRoot("")
		for _, agent := range names {
			if !isHome(project) && doctorHook(agent, filepath.Join(project, guard.ConnectionFile(agent, false))) {
				if !userHook(agent) {
					return fmt.Errorf("%s already has a project hook here. To switch scopes, review argos uninstall --project %s first", agent, agent)
				}
				fmt.Printf("Both %s hooks detected. Refreshing only the global hook. Review the duplicate with argos setup agents.\n", agent)
			}
		}
	}
	preview, err := guard.PlanAgents(plan, root, names, user, remove)
	if err != nil {
		return err
	}
	if len(preview) == 0 {
		fmt.Println("No changes needed.")
		return nil
	}
	fmt.Println("\nProposed changes:")
	for _, line := range preview {
		fmt.Println("  " + check.Clean(line))
	}
	question := "Apply to this project only?"
	if user {
		question = "Apply to ALL projects for this user?"
	}
	if !p.yes(question, false) {
		if p.err != nil {
			return endPrompt(p.err)
		}
		return endPrompt(errCancel)
	}
	if err := plan.Apply(); err != nil {
		return err
	}
	fmt.Println("Saved agent settings. Restart the selected agents to apply the changes.")
	return nil
}
