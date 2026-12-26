package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/guard"
	"github.com/altvoratech/argos/internal/repo"
)

// guardStore is shared by all projects: an agent may work in more than one.
func guardStore() (guard.Store, error) {
	base, err := stateBase()
	return guard.Store{Dir: filepath.Join(base, ".guard")}, err
}

// runGuard always answers. A failure asks the user instead of letting the action pass.
func runGuard(flags *flag.FlagSet, args []string) error {
	scope := flags.String("scope", "", "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *scope != "" && *scope != "global" && *scope != "project" {
		return errors.New("use: argos guard [--scope=global|project]")
	}
	if info, err := os.Stdin.Stat(); err != nil || info.Mode()&os.ModeCharDevice != 0 {
		return errors.New("guard reads the event of an agent. To connect one: argos connect claude  or  argos connect omp")
	}
	event := guard.Event{Scope: *scope}
	err := json.NewDecoder(os.Stdin).Decode(&event)
	var answer guard.Answer
	if err == nil {
		var store guard.Store
		if store, err = guardStore(); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			answer, err = guard.Handle(ctx, store, event)
		}
	}
	if err != nil {
		if event.Name != "" && event.Name != "PreToolUse" {
			return err
		}
		answer = guard.Answer{Specific: &guard.Specific{Event: "PreToolUse", Decision: "ask", Reason: event.Label() + " could not verify this action: " + err.Error()}}
	}
	if answer.Specific == nil {
		return nil
	}
	return writeJSON(os.Stdout, answer, "")
}

func projectRoot() (string, error) {
	git, err := repo.Open(context.Background(), ".")
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(git.Dir)
}

func runAllow(flags *flag.FlagSet, args []string) error {
	span := flags.Duration("for", 2*time.Hour, "")
	end := flags.Bool("end", false, "")
	names, err := mixed(flags, args)
	if err != nil {
		return err
	}
	store, err := guardStore()
	if err != nil {
		return err
	}
	root, err := projectRoot()
	if err != nil {
		return err
	}
	if len(names) == 0 {
		all, err := store.Permissions()
		if err != nil {
			return err
		}
		all = slices.DeleteFunc(all, func(p guard.Permission) bool { return p.Project != root || p.Rule == guard.ReadOnlyRule })
		if len(all) == 0 {
			fmt.Println("No permission is valid in this project.")
		}
		for _, p := range all {
			fmt.Printf("%s  until %s\n", p.Rule, p.Until.Local().Format("2006-01-02 15:04"))
		}
		return nil
	}
	c, err := config.Load(filepath.Join(root, config.FileName))
	if err != nil {
		return err
	}
	var rules []string
	if c.Guard != nil {
		for _, r := range c.Guard.Create {
			rules = append(rules, "create/"+r.Name)
		}
	}
	if len(names) != 1 || !slices.Contains(rules, names[0]) {
		return fmt.Errorf("no rule named %q. There are: %s", strings.Join(names, " "), strings.Join(rules, ", "))
	}
	p := guard.Permission{Project: root, Rule: names[0]}
	if *end {
		if err := store.Set(p); err != nil {
			return err
		}
		fmt.Println("Permission ended.")
		return nil
	}
	if *span <= 0 || *span > 24*time.Hour {
		return errors.New("--for accepts up to 24h")
	}
	if err := guard.Person(p.Rule, fmt.Sprintf("Agents will create files under %s of %s for %s.", p.Rule, root, *span)); err != nil {
		return err
	}
	p.Until = time.Now().Add(*span)
	if err := store.Set(p); err != nil {
		return err
	}
	fmt.Printf("%s allowed until %s. To end it earlier: argos allow %s --end\n", p.Rule, p.Until.Local().Format("15:04"), p.Rule)
	return nil
}

func runReadOnly(flags *flag.FlagSet, args []string) error {
	names, err := mixed(flags, args)
	if err != nil {
		return err
	}
	store, err := guardStore()
	if err != nil {
		return err
	}
	root, err := projectRoot()
	if err != nil {
		return err
	}
	p := guard.Permission{Project: root, Rule: guard.ReadOnlyRule}
	switch strings.Join(names, " ") {
	case "":
		all, err := store.Permissions()
		if err != nil {
			return err
		}
		state := "off"
		if slices.ContainsFunc(all, func(o guard.Permission) bool { return o.Project == root && o.Rule == p.Rule }) {
			state = "on"
		}
		fmt.Println("Read-only is " + state)
		return nil
	case "on":
		p.Until = time.Now().AddDate(10, 0, 0)
		if err := store.Set(p); err != nil {
			return err
		}
		fmt.Println("Agents cannot change " + root + " until: argos readonly off")
		return nil
	case "off":
		if err := guard.Person("off", "Agents will be able to change "+root+"."); err != nil {
			return err
		}
		if err := store.Set(p); err != nil {
			return err
		}
		fmt.Println("Read-only is off")
		return nil
	}
	return errors.New("use: argos readonly on  or  argos readonly off")
}

func runConnect(flags *flag.FlagSet, args []string) error {
	user := flags.Bool("user", false, "")
	names, err := mixed(flags, args)
	if err != nil {
		return err
	}
	if len(names) != 1 || guard.ConnectionFile(names[0], *user) == "" {
		return errors.New("choose the agent: argos connect claude|omp|pi [--user]")
	}
	if *user {
		return manageAgents(true, false, names)
	}
	dir, err := projectRoot()
	if err != nil {
		return err
	}
	if err := projectAgentCheck(dir, names[0]); err != nil {
		return err
	}
	file, err := guard.Connect(names[0], dir)
	var exists guard.ErrExists
	if errors.As(err, &exists) {
		return fmt.Errorf("%w. Add this to it:\n\n%s", err, exists.Content)
	}
	if err != nil {
		return err
	}
	fmt.Printf("Created %s. It works in the next session of the agent.\n", file)
	return nil
}

// mixed accepts options before and after the names.
func mixed(flags *flag.FlagSet, args []string) ([]string, error) {
	var names []string
	for {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		if flags.NArg() == 0 {
			return names, nil
		}
		names, args = append(names, flags.Arg(0)), flags.Args()[1:]
	}
}
