package cli

import (
	"bufio"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/guard"
	"github.com/altvoratech/argos/internal/setup"
	"github.com/altvoratech/argos/internal/skills"
)

func agentUpdates(plan *setup.Plan, root string, user bool) (guard.AgentPlan, error) {
	names := make([]string, len(agentChoices))
	for i, a := range agentChoices {
		names[i] = a.id
	}
	return guard.PlanAgents(plan, root, names, user, guard.UpdateAgent)
}

func runUpdate(flags *flag.FlagSet, args []string) error {
	user := flags.Bool("user", false, "")
	backup := flags.Bool("backup", false, "")
	rollback := flags.Bool("rollback", false, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *backup && *rollback {
		return errors.New("usage: argos update [--user] [--backup | --rollback]")
	}
	var root string
	var plan *setup.Plan
	var err error
	if *user {
		root, err = userRoot()
		if err != nil {
			return err
		}
		plan = setup.NewUser(root)
		fmt.Println("Argos — USER scope: existing agent integrations for ALL projects of this account.")
	} else {
		root, err = skillRoot(true)
		if err != nil {
			return err
		}
		if isHome(root) {
			return errors.New("choose a project outside your home directory root, or use argos update --user for user integrations")
		}
		plan = setup.New(root)
		fmt.Println("Argos — PROJECT scope:", check.Clean(root))
	}
	p := &prompts{input: bufio.NewScanner(os.Stdin)}
	if *rollback {
		if *user {
			if err := guard.CheckUserInstallation(); err != nil {
				return err
			}
		}
		return restoreUpdate(p, plan, root, *user)
	}
	changes, err := agentUpdates(plan, root, *user)
	count := 0
	for _, a := range agentChoices {
		if status := changes.Status[a.id]; status != "" {
			fmt.Printf("  %-14s %s\n", a.name, status)
			if status == guard.Outdated {
				count++
			}
		}
	}
	if err != nil {
		return err
	}
	success := "Updated project guide."
	if count > 0 {
		success = "Updated agent settings. Restart the affected agents to apply the changes."
	}
	if !*user {
		changed, err := updateGuide(plan, root)
		if err != nil {
			return err
		}
		if changed {
			changes.Preview = append(changes.Preview, "Update "+skills.GeneratedPath)
			count++
		}
	}
	if count == 0 {
		fmt.Println("No changes needed.")
		return nil
	}
	question := "Update 1 existing component?"
	if count > 1 {
		question = fmt.Sprintf("Update %d existing components?", count)
	}
	if !*backup {
		return confirmAgents(p, changes.Preview, question, success, plan)
	}
	store, file, _, err := updateStorage(root, *user)
	if err != nil {
		return err
	}
	if err := plan.PlanBackup(store, file); err != nil {
		return err
	}
	changes.Preview = append(changes.Preview, "Save previous version (replaces this scope's last backup): ~/"+file,
		"The private backup may include personal Claude settings. It is not encrypted.")
	return confirmAgents(p, changes.Preview, question, success, store, plan)
}

func updateStorage(root string, user bool) (store *setup.Plan, file, record string, err error) {
	home, err := userRoot()
	if err != nil {
		return nil, "", "", err
	}
	record, err = guard.IntegrationRecord(home)
	if err != nil {
		return nil, "", "", err
	}
	name := "user"
	dir := filepath.Join(filepath.Dir(record), "backups")
	if !user {
		rel, err := filepath.Rel(root, filepath.Join(home, dir))
		if err != nil || filepath.IsLocal(rel) {
			return nil, "", "", errors.New("backup directory must be outside the project")
		}
		name = fmt.Sprintf("project-%x", sha256.Sum256([]byte(root)))
	}
	return setup.NewUser(home), filepath.Join(dir, name+".argos-backup"), record, nil
}

func restoreUpdate(p *prompts, plan *setup.Plan, root string, user bool) error {
	store, file, record, err := updateStorage(root, user)
	if err != nil {
		return err
	}
	allowed := []string{skills.GeneratedPath}
	if user {
		allowed[0] = record
	}
	for _, a := range agentChoices {
		allowed = append(allowed, guard.ConnectionFile(a.id, user))
	}
	paths, err := plan.PlanRestore(store, file, allowed)
	if err != nil {
		return err
	}
	for i, path := range paths {
		paths[i] = "Restore " + filepath.Join(root, path)
	}
	return confirmAgents(p, paths, "Restore the previous version?", "Restored the previous version. Restart affected agents.", store, plan)
}

func updateGuide(plan *setup.Plan, root string) (bool, error) {
	// A project can have agent hooks without an Argos configuration.
	if _, err := os.Lstat(filepath.Join(root, skills.GeneratedPath)); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	data, err := plan.Read(config.FileName)
	if err != nil {
		return false, err
	}
	if data == nil {
		return false, errors.New("cannot refresh the project guide without argos.toml")
	}
	c, err := config.Parse(filepath.Join(root, config.FileName), data)
	if err != nil {
		return false, err
	}
	doc, err := skills.Generate(c)
	if err != nil {
		return false, err
	}
	return skills.PlanGuide(plan, doc, false, true)
}
