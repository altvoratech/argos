package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/altvoratech/argos/internal/lang"
	"io"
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

// Native adapters require an explicit decision even on parse or storage errors.
func runGuard(flags *flag.FlagSet, args []string) error {
	scope := flags.String("scope", "", "")
	adapter := flags.String("adapter", "", "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *scope != "" && *scope != "global" && *scope != "project" ||
		*adapter != "" && *adapter != "antigravity" && *adapter != "opencode" {
		return errors.New("use: argos guard [--scope=global|project] [--adapter=antigravity|opencode]")
	}
	if info, err := os.Stdin.Stat(); err != nil || info.Mode()&os.ModeCharDevice != 0 {
		return errors.New("guard reads the event of an agent. To connect one: argos connect claude  or  argos connect omp")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	store, err := guardStore()
	if *adapter == "antigravity" {
		if err != nil {
			return writeJSON(os.Stdout, map[string]string{"decision": "deny", "reason": lang.T("Argos cannot locate its state directory.")}, "")
		}
		// Antigravity lets the action run when its own timeout expires. Fail
		// before it, with no output: the launcher then answers for the event.
		reply := make(chan any, 1)
		go func() { reply <- guard.Antigravity(ctx, store, *scope, os.Stdin) }()
		select {
		case answer := <-reply:
			return writeJSON(os.Stdout, answer, "")
		case <-time.After(17 * time.Second):
			return errors.New("the Antigravity event was not verified in time")
		}
	}
	event := guard.Event{Scope: *scope}
	var answer guard.Answer
	if err == nil {
		decoder := json.NewDecoder(os.Stdin)
		err = decoder.Decode(&event)
		if *adapter == "opencode" {
			event.Adapter, event.Audit = *adapter, true
			if err == nil && decoder.Decode(new(json.RawMessage)) != io.EOF {
				err = errors.New("expected one OpenCode event")
			}
		}
		if err == nil {
			answer, err = guard.Handle(ctx, store, event)
		}
	}
	if *adapter == "opencode" {
		if err != nil {
			answer.Specific = &guard.Specific{Event: "PreToolUse", Decision: "deny", Reason: event.Label() + " " + lang.T("could not verify this OpenCode action.")}
		}
		return writeJSON(os.Stdout, answer, "")
	}
	if err != nil {
		if event.Name != "" && event.Name != "PreToolUse" {
			return err
		}
		answer = guard.Answer{Specific: &guard.Specific{Event: "PreToolUse", Decision: "ask", Reason: event.Label() + " " + lang.T("could not verify this action:") + " " + lang.Text(err.Error())}}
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
			fmt.Println(lang.T("No permission is valid in this project."))
		}
		for _, p := range all {
			fmt.Printf(lang.T("%s  until %s\n"), p.Rule, p.Until.Local().Format("2006-01-02 15:04"))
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
		fmt.Println(lang.T("Permission ended."))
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
	fmt.Printf(lang.T("%s allowed until %s. To end it earlier: argos allow %s --end\n"), p.Rule, p.Until.Local().Format("15:04"), p.Rule)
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
		fmt.Println(lang.T("Read-only is " + state))
		return nil
	case "on":
		p.Until = time.Now().AddDate(10, 0, 0)
		if err := store.Set(p); err != nil {
			return err
		}
		fmt.Printf(lang.T("Agents cannot change %s until: argos readonly off\n"), root)
		return nil
	case "off":
		if err := guard.Person("off", "Agents will be able to change "+root+"."); err != nil {
			return err
		}
		if err := store.Set(p); err != nil {
			return err
		}
		fmt.Println(lang.T("Read-only is off"))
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
		return errors.New("choose the agent: argos connect " + agentNames + " [--user]")
	}
	if *user || names[0] == "antigravity" || names[0] == "opencode" {
		return manageAgents(*user, false, names)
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
	fmt.Printf(lang.T("Created %s. It works in the next session of the agent.\n"), file)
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
