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
			return errors.New("choose a project outside your home directory root, or use argos user update for account hooks")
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
			detail := string(status)
			if !*user && userHook(a.id) {
				detail = "project: " + detail + "; user hook detected (argos user update)"
			}
			fmt.Printf("  %-14s %s\n", a.name, detail)
			if status == guard.Outdated {
				count++
			}
		}
	}
	if err != nil {
		return err
	}
	if !*user {
		fmt.Println("For rules and skill cleanup: argos project update. For account hooks: argos user update.")
	}
	success := "Updated project guide."
	if count > 0 {
		success = "Updated agent settings. Restart the affected agents to apply the changes."
	}
	var scan, enrich bool
	if !*user {
		changed, err := updateGuide(plan, root)
		if err != nil {
			return err
		}
		installed, err := skills.InstalledContext(plan)
		if err != nil {
			return err
		}
		if installed {
			choice := p.choose("Refresh existing documentation context? 1 skip / 2 local / 3 souei (runs the installed analyzer after confirmation)", "skip", "skip", "local", "souei")
			if p.err != nil {
				return endPrompt(p.err)
			}
			scan, enrich = choice != "skip", choice == "souei"
		}
		if scan {
			changes.Preview = append(changes.Preview, contextPreview(enrich))
			count++
			success = "Refreshed project documentation context."
			if count > 1 {
				success += " Restart the affected agents to apply hook updates."
			}
		} else if changed {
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
	var store *setup.Plan
	var file string
	if *backup {
		store, file, _, err = updateStorage(root, *user)
		if err != nil {
			return err
		}
		changes.Preview = append(changes.Preview, "Save previous version (replaces this scope's last backup): ~/"+file,
			"The private backup may include personal Claude or Antigravity settings. It is not encrypted.")
	}
	if !p.confirm(changes.Preview, question) {
		return endPrompt(p.err)
	}
	if scan {
		c, err := docsConfig(plan, root, true)
		if err != nil {
			return err
		}
		if err := planScan(plan, root, c, enrich); err != nil {
			return err
		}
		if !hasWrites(plan) {
			fmt.Println("No changes needed.")
			return nil
		}
	}
	if store != nil {
		if err := plan.PlanBackup(store, file); err != nil {
			return err
		}
		return applyPlans(success, store, plan)
	}
	return applyPlans(success, plan)
}

func hasWrites(plan *setup.Plan) bool {
	for range plan.Pending() {
		return true
	}
	return false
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
	return setup.NewUser(home), filepath.ToSlash(filepath.Join(dir, name+".argos-backup")), record, nil
}

func restoreUpdate(p *prompts, plan *setup.Plan, root string, user bool) error {
	store, file, record, err := updateStorage(root, user)
	if err != nil {
		return err
	}
	allowed := []string{skills.GeneratedPath}
	if user {
		allowed[0] = record
	} else {
		allowed = append(allowed, skills.ContextPaths()...)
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
	return confirmAgents(p, paths, "Restore the previous version?", "Restored the previous version. Restart affected agents.", nil, store, plan)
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
	doc, err := skills.Generate(plan, c)
	if err != nil {
		return false, err
	}
	return skills.PlanGuide(plan, doc, false, true)
}
