package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/docscan"
	"github.com/altvoratech/argos/internal/guard"
	"github.com/altvoratech/argos/internal/lang"
	"github.com/altvoratech/argos/internal/setup"
	"github.com/altvoratech/argos/internal/skills"
	"github.com/altvoratech/argos/internal/souei"
	"github.com/altvoratech/argos/internal/verify"
)

func reviewProject(action string, args []string) error {
	enrich := action == "update" && slices.Equal(args, []string{"--souei"})
	if action == "restore" {
		if len(args) != 1 || len(args[0]) != 26 || strings.Trim(args[0], "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" {
			return errors.New("use: argos project restore ID (printed by argos project update)")
		}
	} else if len(args) != 0 && !enrich {
		return errors.New("use: argos project status | argos project update [--souei]")
	}
	root, err := skillRoot(true)
	if err != nil {
		return err
	}
	if isHome(root) {
		return errors.New("choose a project outside your home directory root. For account hooks: argos user")
	}
	fmt.Println(lang.T("PROJECT —"), check.Clean(root))
	plan := setup.New(root)
	if action == "restore" {
		return restoreProject(plan, root, args[0])
	}
	data, err := plan.ReadLimit(config.FileName, 2<<20)
	if err != nil {
		return err
	}
	hasConfig := data != nil
	if !hasConfig {
		if action != "status" {
			return errors.New("no project argos.toml; run argos project setup first")
		}
		fmt.Println(lang.T("No project rules yet. Start here: argos project setup (or preview rules: argos project rules)"))
		data = []byte(projectTemplate)
	}
	c, err := config.Parse(filepath.Join(root, config.FileName), data)
	if err != nil {
		return errors.New("invalid project configuration; run argos project validate")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	report, err := docscan.Survey(ctx, root, "")
	if err != nil {
		return err
	}
	changes := report.ChangeSet
	state, err := skills.ContextState(ctx, root, report)
	if err != nil {
		return err
	}
	installed, err := skills.List(root)
	if err != nil {
		return err
	}
	items, err := reviewItems(root, c, changes, installed)
	if err != nil {
		return err
	}
	rules, err := collectRulesFrom(root, c, data, hasConfig, changes, installed)
	if err != nil {
		return err
	}
	if hasConfig {
		fmt.Println(lang.T("Rules: local argos.toml. Static checks use Git; commands run on working files."))
	}
	if hasConfig && (slices.Contains(changes.Unstaged, config.FileName) || slices.Contains(changes.Untracked, config.FileName)) {
		fmt.Println(lang.T("Your local rules are not fully staged. Review argos.toml before sharing them."))
	}
	fmt.Printf(lang.T("Skills: %d installed. Project context: %s.\n"), len(installed), lang.T(state))
	if action == "status" {
		if hasConfig && state == skills.NoContext {
			guide, err := plan.ReadLimit(skills.GeneratedPath, 1<<20)
			if err != nil {
				return err
			}
			if guide != nil {
				text, err := skills.Generate(plan, c)
				if err != nil {
					return err
				}
				if !slices.Equal(text, guide) {
					fmt.Println(lang.T("Review: the Argos guide differs from the saved rules."))
				}
			} else {
				fmt.Println(lang.T("No Argos guide. To create one: argos project setup skills"))
			}
		}
		if hasConfig && c.Verify != nil {
			fmt.Println(lang.T("Git rules:"), strings.Join(verify.Names(*c.Verify), ", "))
		}
		if c.Guard != nil && c.Guard.Skills != nil && c.Guard.Skills.Enabled {
			for _, rule := range c.Guard.Skills.Require {
				fmt.Printf(lang.T("  %s: %s on %s requires %s\n"), rule.Name, strings.Join(rule.On, "/"), check.Clean(strings.Join(rule.Files, ", ")), strings.Join(rule.Skills, ", "))
			}
		} else {
			fmt.Println(lang.T("Skill read checks: off"))
		}
		projStatus, projErr := projectAgentUpdates(root)
		if projErr != nil && len(projStatus) == 0 {
			fmt.Println(lang.T("optional Project hooks: cannot inspect project agent integrations"))
		}
		doctorAgents(root, c, nil, projStatus)
		label := "Souei (optional):"
		if needsSouei(c.Verify) {
			label = "Souei (required):"
		}
		if program, err := souei.Find(root); err == nil {
			fmt.Println(lang.T(label), check.Clean(program))
		} else {
			fmt.Println(lang.T(label), lang.Text(check.Clean(err.Error())))
		}
		if _, supported := doctorGit(); supported {
			if _, err := os.Lstat(filepath.Join(root, ".git")); err == nil {
				if hooks, err := setup.GitHooks(root); err == nil {
					missingHook, blockedHook, allInstalled := false, false, true
					huskyDir := ""
					for _, hook := range hooks {
						fmt.Println(lang.T("Git hook:"), lang.Text(check.Clean(hook)))
						hookPath := ""
						for _, status := range []string{": missing", ": installed", ": custom", ": not executable"} {
							if trimmed, ok := strings.CutSuffix(hook, status); ok {
								hookPath = trimmed
								if status != ": installed" {
									allInstalled = false
								}
								if status == ": missing" {
									missingHook = true
								} else if status == ": custom" || status == ": not executable" {
									blockedHook = true
								}
								break
							}
						}
						if hookPath != "" {
							if dir := path.Dir(hookPath); path.Base(dir) == "_" {
								huskyDir = dir
								blockedHook = true
							}
						}
					}
					if hasConfig && c.Verify != nil && missingHook && !blockedHook {
						fmt.Println(lang.T("Install missing Git hooks with: argos project setup hooks"))
					} else if c.Verify != nil && huskyDir != "" && !allInstalled {
						parent := path.Dir(huskyDir)
						fmt.Printf(lang.T("Git hooks: %s may be generated by Husky; integrate Argos manually in %s and %s\n"),
							check.Clean(huskyDir), check.Clean(path.Join(parent, "commit-msg")), check.Clean(path.Join(parent, "pre-push")))
					}
				} else {
					fmt.Println(lang.T("Git hooks: cannot inspect the active directory; check core.hooksPath and the Argos installation"))
				}
				ciPlan := setup.New(root)
				if wf, err := ciPlan.ReadLimit(setup.CIPath, 1<<20); err == nil && wf != nil || errors.Is(err, setup.ErrTooLarge) {
					fmt.Println("GitHub Actions:", setup.CIPath, lang.T("present (not validated)"))
				} else if c.Verify != nil {
					if err != nil {
						var pathErr *os.PathError
						if errors.As(err, &pathErr) || strings.HasPrefix(err.Error(), root+":") {
							fmt.Println(lang.T("GitHub Actions: cannot inspect"), setup.CIPath)
						} else {
							fmt.Println("GitHub Actions:", lang.Text(check.Clean(err.Error())))
						}
					} else if line := ciStatusLine(ciPlan, root, needsSouei(c.Verify)); line != "" {
						fmt.Println(lang.Text(line))
					}
				}
			}
		}
		if len(rules.Suggestions) > 0 {
			fmt.Printf(lang.T("Rule suggestions: %d available (preview: argos project rules)\n"), len(rules.Suggestions))
		}
		if len(rules.UnconfiguredSkills) > 0 {
			fmt.Printf(lang.T("Unconfigured skills: %s\n"), check.Clean(strings.Join(rules.UnconfiguredSkills, ", ")))
		}
		if !hasConfig {
			return nil
		}
		for _, item := range items {
			if item.addRoot != "" || item.dropRoot != "" || item.skill.Name != "" && item.skill.Path == "" || item.unmatched {
				fmt.Println(lang.T("Review:"), lang.Text(check.Clean(item.label)))
			}
		}
		fmt.Println(lang.T("Review rules, archive skills and sync guides: argos project update"))
		fmt.Println(lang.T("Check staged files: argos project verify   Account hooks: argos user"))
		return nil
	}
	projStatus, _ := projectAgentUpdates(root)
	for _, status := range projStatus {
		if status == guard.Outdated {
			fmt.Println("Note: project agent hooks have updates available. Run: argos project update --hooks")
			break
		}
	}
	showItems(items)
	p := &prompts{input: bufio.NewScanner(os.Stdin)}
	selected, err := chooseRules(p, rules.Suggestions, len(items), "sync guides only")
	if err != nil {
		return err
	}
	edits, archive, err := selectChanges(p, c, items, selected)
	if err != nil {
		return endPrompt(err)
	}
	var preview []string
	for _, edit := range edits {
		if edit.Remove {
			preview = append(preview, "Remove "+edit.ID)
		} else {
			preview = append(preview, "Update "+edit.ID+": "+strings.Join(edit.Values, ", "))
		}
	}
	if len(edits) != 0 {
		data, err = config.Review(data, edits)
		if err != nil {
			return err
		}
		c, err = config.Parse(c.Path, data)
		if err != nil {
			return err
		}
	}
	opts, additions, err := selectedRules(p, c, rules.Suggestions, len(items), selected)
	if err != nil {
		return err
	}
	if opts.Changes() {
		data, err = config.Configure(data, opts)
		if err != nil {
			return err
		}
		hadVerify := c.Verify != nil
		c, err = config.Parse(c.Path, data)
		if err != nil {
			return err
		}
		if !hadVerify && c.Verify != nil {
			preview = append(preview, "Add [verify] (staged secret detection)")
		}
		preview = append(preview, additions...)
	}
	if len(edits) != 0 || opts.Changes() {
		if err = plan.Put(config.FileName, data); err != nil {
			return err
		}
	}
	if len(archive) != 0 {
		lines, err := archiveSkills(root, plan, archive)
		if err != nil {
			return err
		}
		preview = append(preview, lines...)
	}
	return finishReview(plan, root, c, preview, enrich)
}

// Both rule application and migration review commit the policy and its
// generated documents together, with a single confirmation and undo ID.
func finishReview(plan *setup.Plan, root string, c *config.Config, preview []string, enrich bool) error {
	guide, err := plan.ReadLimit(skills.GeneratedPath, 1<<20)
	if err != nil {
		return err
	}
	scan := enrich || skills.Scanned(guide) || needsContext(c)
	if scan {
		if !enrich {
			if err := planScan(plan, root, c, false); err != nil {
				return err
			}
			if !hasWrites(plan) {
				fmt.Println("Already current. Nothing written.")
				return nil
			}
		}
		preview = append(preview, contextPreview(enrich))
	} else if guide != nil {
		doc, err := skills.Generate(plan, c)
		if err != nil {
			return err
		}
		changed, err := skills.PlanGuide(plan, doc, false, true)
		if err != nil {
			return err
		}
		if changed {
			preview = append(preview, "Refresh "+skills.GeneratedPath)
		}
	}
	if len(preview) == 0 {
		fmt.Println("No changes needed. For both guides and context: argos project setup skills (choose context).")
		return nil
	}
	id := rand.Text()
	store, file, err := reviewStorage(root, id)
	if err != nil {
		return err
	}
	preview = append(preview, "Keep a private, unencrypted backup outside the project: ~/"+file)
	if err := confirmProject("apply", root, preview); err != nil {
		return err
	}
	if enrich {
		if err := planScan(plan, root, c, true); err != nil {
			return err
		}
	}
	if !hasWrites(plan) {
		fmt.Println("Already current. Nothing written.")
		return nil
	}
	if err := plan.PlanReviewBackup(store, file); err != nil {
		return err
	}
	if err := store.Apply(); err != nil {
		return err
	}
	fmt.Println("Undo this review: argos project restore", id)
	return applyPlans("Project updated. Review changes before staging. No hooks, agent settings or Git index changed.", plan)
}

// Run setup.PlanCI without Apply so CI readiness matches argos project setup ci
// (lockfile precedence, versions, integrity hashes and Souei) read-only.
func ciStatusLine(ciPlan *setup.Plan, root string, needSouei bool) string {
	data, err := ciPlan.ReadLimit("package.json", 1<<20)
	if err != nil {
		return "GitHub Actions: not configured"
	}
	if data == nil {
		return "GitHub Actions: no Argos workflow (automatic setup requires a locked npm project)"
	}
	if _, err := setup.PlanCI(ciPlan, root, needSouei); err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) || strings.HasPrefix(err.Error(), root+":") {
			return "GitHub Actions: not configured"
		}
		msg := strings.TrimPrefix(check.Clean(err.Error()), "GitHub Actions ")
		return "GitHub Actions: not configured (" + msg + ")"
	}
	return "GitHub Actions: not configured (optional: argos project setup ci)"
}

func confirmProject(word, root string, changes []string) error {
	var text strings.Builder
	fmt.Fprintln(&text, "PROJECT only:", check.Clean(root))
	for _, line := range changes {
		fmt.Fprintln(&text, "  "+check.Clean(line))
	}
	return guard.Person(word, text.String())
}

func reviewStorage(root, id string) (*setup.Plan, string, error) {
	store, file, _, err := updateStorage(root, false)
	if err != nil {
		return nil, "", err
	}
	return store, filepath.ToSlash(filepath.Join(strings.TrimSuffix(file, ".argos-backup"), id+".argos-backup")), nil
}

func restoreProject(plan *setup.Plan, root, id string) error {
	store, file, err := reviewStorage(root, id)
	if err != nil {
		return err
	}
	paths, err := plan.PlanReviewRestore(store, file)
	if err != nil {
		return err
	}
	if err := confirmProject("restore", root, paths); err != nil {
		return err
	}
	return applyPlans("Restored project review. Check freshness with argos project.", store, plan)
}

// Only archive explicitly selected skill trees. Keep the plan's checks on
// every original file and never follow a mirror or an embedded link.
func archiveSkills(root string, plan *setup.Plan, archive []skills.Skill) ([]string, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	var lines []string
	var total, files int
	for _, s := range archive {
		folder := path.Dir(s.Path)
		if skills.Document(s.Path) != s.Name || s.Name == "argos" || s.Name == "argos-reconcile" {
			return nil, errors.New("not an archivable project skill")
		}
		for _, base := range []string{".agents/skills", ".claude/skills"} {
			other := path.Join(base, s.Name)
			if other != folder {
				if _, err := dir.Lstat(other); !errors.Is(err, os.ErrNotExist) {
					return nil, fmt.Errorf("%s has another copy or mirror; resolve it with its installer first", s.Name)
				}
			}
		}
		before := files
		found := false
		err := fs.WalkDir(dir.FS(), folder, func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.Name() == ".git" || entry.Type()&os.ModeSymlink != 0 {
				return errors.New("skill contains a link or nested repository; use its installer")
			}
			if entry.IsDir() {
				return nil
			}
			files++
			if files > 512 || !entry.Type().IsRegular() {
				return errors.New("archive limited to 512 regular files")
			}
			data, err := plan.ReadLimit(name, 2<<20)
			if err != nil {
				return err
			}
			total += len(data)
			if total > 16<<20 {
				return errors.New("skill archive exceeds 16 MiB")
			}
			if name == s.Path {
				found = true
				if skills.Digest(data) != s.Digest {
					return errors.New("skill changed during review; try again")
				}
			}
			return plan.Remove(name)
		})
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, errors.New("skill disappeared during review; try again")
		}
		lines = append(lines, fmt.Sprintf("Archive and remove %s/ (%d files including assets)", folder, files-before))
	}
	return append(lines, "Installation lockfiles stay unchanged. An external installer may bring skills back."), nil
}
