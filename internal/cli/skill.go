package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/setup"
	"github.com/altvoratech/argos/internal/skills"
)

func runSkill(flags *flag.FlagSet, args []string) error {
	json := flags.Bool("json", false, "")
	scan := flags.Bool("scan", false, "")
	enrich := flags.Bool("souei", false, "")
	since := flags.String("since", "", "")
	names, err := mixed(flags, args)
	if err != nil {
		return err
	}
	if len(names) != 1 {
		return errors.New("use: argos skill init|preview|update|check|list")
	}
	action := names[0]
	if *scan && action != "update" || !*scan && (*enrich || *since != "") {
		return errors.New("use: argos skill update --scan [--souei] [--since REV]")
	}
	switch action {
	case "init", "preview", "update", "check":
		if *json {
			return errors.New("--json is only available for argos skill list")
		}
	case "list":
	default:
		return fmt.Errorf("unknown skill command %q. See: argos help skill", action)
	}
	root, err := skillRoot(action == "list")
	if err != nil {
		return err
	}
	if action == "list" {
		return listSkills(root, *json)
	}
	if *scan {
		return scanSkill(root, *since, *enrich, "")
	}
	return projectSkill(root, action)
}

// Unlike config.Find, a project skill must never fall back to the user's file.
// A checkout without a configuration can still have local skills to list.
func skillRoot(list bool) (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for dir := cwd; ; dir = filepath.Dir(dir) {
		file := filepath.Join(dir, config.FileName)
		if info, err := os.Lstat(file); err == nil {
			if !list && !info.Mode().IsRegular() {
				return "", fmt.Errorf("%s must be a regular file, not a link or directory", file)
			}
			return dir, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			cwd = dir
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	if list {
		return cwd, nil
	}
	return "", fmt.Errorf("no project %s found. Create one with: argos init --skill", config.FileName)
}

func listSkills(root string, json bool) error {
	list, err := skills.List(root)
	if err != nil {
		return err
	}
	if json {
		type entry struct {
			Name string `json:"name"`
			Path string `json:"path"`
		}
		entries := make([]entry, len(list))
		for i, skill := range list {
			entries[i] = entry{skill.Name, filepath.ToSlash(skill.Path)}
		}
		return writeJSON(os.Stdout, entries, "  ")
	}
	if len(list) == 0 {
		fmt.Println("No project skills found.")
	}
	for _, skill := range list {
		fmt.Printf("%s  %s\n", skill.Name, filepath.ToSlash(skill.Path))
	}
	return nil
}

func projectSkill(root, action string) error {
	c, err := config.Load(filepath.Join(root, config.FileName))
	if err != nil {
		return err
	}
	plan := setup.New(root)
	text, err := skills.Generate(plan, c)
	if err != nil {
		return err
	}
	switch action {
	case "preview":
		_, err := os.Stdout.Write(text)
		return err
	case "check":
		err := skills.Check(root, text)
		var conflict skills.Conflict
		if errors.As(err, &conflict) {
			fmt.Println(conflict)
			return Status(check.Warning)
		}
		if err != nil {
			return err
		}
	default:
		changed, err := skills.Install(plan, text, action == "update")
		if err != nil {
			return err
		}
		if changed {
			fmt.Printf("Wrote %s.\n", skills.GeneratedPath)
			return nil
		}
	}
	if action == "check" {
		state, err := skills.ContextState(context.Background(), root, nil)
		if err != nil {
			return err
		}
		if state == skills.StaleContext || state == skills.NoContext && needsContext(c) {
			fmt.Println("Project context:", projectContextHint(state, needsContext(c)))
			return Status(check.Warning)
		}
	}
	fmt.Printf("%s is up to date.\n", skills.GeneratedPath)
	return nil
}
