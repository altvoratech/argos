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
	{"antigravity", "Antigravity CLI (agy)"}, {"opencode", "OpenCode v2"},
}

const (
	agentNames       = "claude|omp|pi|antigravity|opencode"
	antigravityLimit = "Antigravity CLI (agy 1.6.4): runtime hook failures can fail open and let actions run."
	openCodeLimit    = "OpenCode v2 only: checks require the plugin to load and receive the tool event."
)

func agentLimit(agent string) string {
	switch agent {
	case "antigravity":
		if filepath.Separator == '\\' {
			return "Antigravity hook installation is unavailable on Windows."
		}
		return antigravityLimit
	case "opencode":
		return openCodeLimit
	}
	return ""
}

func agentStatus(agent string) string {
	if agent == "antigravity" {
		agent = "agy"
	}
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
		return errors.New("choose one scope: argos uninstall --user|--project [" + agentNames + "]")
	}
	return manageAgents(*user, true, names)
}

func userRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) || filepath.Dir(home) == filepath.Clean(home) {
		return "", errors.New("cannot determine a safe home directory")
	}
	return home, nil
}

// User setup never calls project setup or loads project configuration. The
// current checkout is inspected only for overlapping agent connections.
func manageAgents(user, remove bool, names []string) error {
	if len(names) > 0 && guard.ConnectionFile(names[0], user) == "" {
		return errors.New("choose an agent: " + agentNames)
	}
	var root string
	var plan *setup.Plan
	var err error
	if user {
		root, err = userRoot()
		if err != nil {
			return err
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
	action := guard.InstallAgent
	verb := "Install"
	if remove {
		action = guard.RemoveAgent
		verb = "Remove"
		fmt.Println("Only matching Argos integrations will be removed. This does not uninstall the CLI.")
	}
	p := &prompts{input: bufio.NewScanner(os.Stdin)}
	if len(names) == 0 {
		fmt.Println("Enter skips an agent. Type q to cancel.")
		for _, a := range agentChoices {
			if filepath.Separator == '\\' && a.id == "antigravity" {
				continue
			}
			status := agentStatus(a.id)
			if doctorHook(a.id, filepath.Join(root, guard.ConnectionFile(a.id, user))) {
				if !remove {
					refresh := "argos project update --hooks"
					if user {
						refresh = "argos user update"
					}
					fmt.Printf("%s: Argos hook detected. To review or refresh: %s\n", a.name, refresh)
					continue
				}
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
	var checkScope func() error
	if !remove {
		// For Antigravity and OpenCode, a marker alone isn't proof of
		// ownership. Have PlanAgents validate the installed group or plugin.
		if user && len(names) == 1 && names[0] != "antigravity" && names[0] != "opencode" && userHook(names[0]) {
			fmt.Println("Argos hook detected. To review or refresh: argos user update. No changes made.")
			return nil
		}
		// The opposite scope isn't in this plan. Check again after the preview
		// in case another terminal installed a hook while waiting for consent.
		checkScope = func() error {
			if !user {
				for _, agent := range names {
					if err := projectAgentCheck(root, agent); err != nil {
						return err
					}
				}
				return nil
			}
			project := doctorRoot("")
			if !isHome(project) {
				for _, agent := range names {
					if doctorHook(agent, filepath.Join(project, guard.ConnectionFile(agent, false))) {
						return fmt.Errorf("%s already has a project hook here. To switch scopes, review argos uninstall --project %s first", agent, agent)
					}
				}
			}
			return nil
		}
		if err := checkScope(); err != nil {
			return err
		}
	}
	changes, err := guard.PlanAgents(plan, root, names, user, action)
	if err != nil {
		return err
	}
	if !remove {
		for _, agent := range names {
			if limit := agentLimit(agent); limit != "" && changes.Status[agent] == guard.Outdated {
				changes.Preview = append(changes.Preview, limit)
			}
		}
	}
	question := "Apply to this project only?"
	if user {
		question = "Apply to ALL projects for this user?"
	}
	return confirmAgents(p, changes.Preview, question, "Saved agent settings. Restart the selected agents to apply the changes.", checkScope, plan)
}

func (p *prompts) confirm(preview []string, question string) bool {
	fmt.Println("\nProposed changes:")
	for _, line := range preview {
		fmt.Println("  " + check.Clean(line))
	}
	if !p.yes(question, false) {
		if p.err == nil {
			p.err = errCancel
		}
		return false
	}
	return true
}

func confirmAgents(p *prompts, preview []string, question, success string, checkScope func() error, plans ...*setup.Plan) error {
	if len(preview) == 0 {
		fmt.Println("No changes needed.")
		return nil
	}
	if !p.confirm(preview, question) {
		return endPrompt(p.err)
	}
	if checkScope != nil {
		if err := checkScope(); err != nil {
			return err
		}
	}
	return applyPlans(success, plans...)
}

func applyPlans(success string, plans ...*setup.Plan) error {
	for _, plan := range plans {
		if err := plan.Apply(); err != nil {
			return err
		}
	}
	fmt.Println(success)
	return nil
}
