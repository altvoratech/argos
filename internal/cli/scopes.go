package cli

import (
	"errors"
	"flag"
	"fmt"
	"github.com/altvoratech/argos/internal/lang"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/altvoratech/argos/internal/config"
)

// Scope is fixed before dispatch. In particular a second flag must never turn
// a project invocation into a change to every checkout (or vice versa).
func scoped(scope string, args []string) error {
	if len(args) == 0 || scope == "user" && slices.Equal(args, []string{"status"}) {
		if scope == "project" {
			return reviewProject("status", nil)
		}
		fmt.Println(lang.T("Account hooks only. For rules and skills: argos project"))
		fmt.Println(lang.T("Install: argos user setup   Refresh: argos user update   Remove: argos user uninstall"))
		return Run([]string{"doctor", "--user"})
	}
	if helpWord(args[0]) {
		return showHelp(append([]string{scope}, args[1:]...))
	}
	action, rest := args[0], args[1:]
	if len(rest) == 1 && helpWord(rest[0]) {
		return showHelp([]string{scope, action})
	}
	for _, a := range rest {
		key, _, _ := strings.Cut(a, "=")
		switch key {
		case "-user", "--user", "-config", "--config", "-project", "--project":
			return fmt.Errorf("the %s command already fixes the scope; omit %s", scope, key)
		}
	}
	if scope == "user" {
		if actions := []string{"setup", "doctor", "connect", "uninstall", "update"}; !slices.Contains(actions, action) {
			return didYouMean(errors.New("user commands manage only account integrations. See: argos help user"), scopedLikely(scope, action, actions))
		}
		return Run(append([]string{action, "--user"}, rest...))
	}
	switch action {
	case "status", "update", "restore":
		if action == "update" && len(rest) != 0 && rest[0] == "--hooks" {
			if len(rest) > 2 || len(rest) == 2 && rest[1] != "--backup" && rest[1] != "--rollback" {
				return errors.New("use: argos project update --hooks [--backup | --rollback]")
			}
			return Run(append([]string{"update"}, rest[1:]...))
		}
		return endPrompt(reviewProject(action, rest))
	case "doctor", "rules":
		flags := flag.NewFlagSet(action, flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		flags.Usage = func() {}
		var err error
		if action == "rules" {
			err = runRules(flags, rest)
		} else {
			err = doctor(flags, rest, true)
		}
		if errors.Is(err, flag.ErrHelp) {
			return showHelp([]string{"project", action})
		}
		return endPrompt(err)
	case "validate", "verify", "impact":
		root, err := skillRoot(false)
		if err != nil {
			return err
		}
		return Run(append([]string{action, "--config", filepath.Join(root, config.FileName)}, rest...))
	case "uninstall":
		return Run(append([]string{action, "--project"}, rest...))
	case "init", "setup", "connect", "docs", "skill", "allow", "readonly":
		return Run(args)
	default:
		return didYouMean(errors.New("unknown project command. See: argos help project"), scopedLikely(scope, action, []string{"status", "update", "restore", "doctor", "rules", "validate", "verify", "impact",
			"uninstall", "init", "setup", "connect", "docs", "skill", "allow", "readonly"}))
	}
}
