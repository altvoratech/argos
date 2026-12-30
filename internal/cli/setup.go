package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/glob"
	"github.com/altvoratech/argos/internal/guard"
	"github.com/altvoratech/argos/internal/setup"
	"github.com/altvoratech/argos/internal/skills"
	"github.com/altvoratech/argos/internal/souei"
	"github.com/altvoratech/argos/internal/verify"
)

// Prompts are line oriented so they work with screen readers and plain terminals.
// EOF, even at the final prompt, is never consent.
type prompts struct {
	input *bufio.Scanner
	err   error
}

func (p *prompts) line(label string) string {
	if p.err != nil {
		return ""
	}
	fmt.Print(label, " ")
	if !p.input.Scan() {
		p.err = p.input.Err()
		if p.err == nil {
			p.err = errors.New("input closed; no changes made")
		}
		return ""
	}
	value := strings.TrimSpace(p.input.Text())
	if strings.EqualFold(value, "q") {
		p.err = errCancel
	}
	return value
}

var errCancel = errors.New("setup cancelled")

func (p *prompts) choose(label, def string, choices ...string) string {
	for p.err == nil {
		s := strings.ToLower(p.line(label + " [" + def + "]"))
		if s == "" {
			return def
		}
		for i, option := range choices {
			if s == option || s == fmt.Sprint(i+1) || len(s) == 1 && strings.HasPrefix(option, s) {
				return option
			}
		}
		if p.err == nil {
			fmt.Println("Choose", strings.Join(choices, " / "), "or q to cancel.")
		}
	}
	return def
}

func (p *prompts) yes(question string, current bool) bool {
	def := "no"
	if current {
		def = "yes"
	}
	return p.choose(question+" (y/n)", def, "yes", "no") == "yes"
}

var sourceManifests = []struct{ file, name, extensions string }{
	{"go.mod", "Go", "go"}, {"tsconfig.json", "TypeScript", "ts tsx mts cts"},
	{"package.json", "JavaScript", "js jsx mjs cjs"}, {"pyproject.toml", "Python", "py"},
	{"requirements.txt", "Python", "py"}, {"Cargo.toml", "Rust", "rs"},
	{"pom.xml", "Java", "java"}, {"build.gradle.kts", "Kotlin", "kt kts java"},
}

// Detect source patterns from manifests, without traversing dependencies or
// running package managers. A mixed project can match more than one language.
func sources(root string) (string, []string) {
	var languages, files []string
	for _, kind := range sourceManifests {
		if info, err := os.Stat(filepath.Join(root, kind.file)); err != nil || !info.Mode().IsRegular() || slices.Contains(languages, kind.name) {
			continue
		}
		languages = append(languages, kind.name)
		for ext := range strings.FieldsSeq(kind.extensions) {
			pattern := "*." + ext
			if !slices.Contains(files, pattern) {
				files = append(files, pattern)
			}
		}
	}
	if len(files) == 0 {
		return "not detected", []string{"src/**"}
	}
	return strings.Join(languages, ", "), files
}

func runSetup(flags *flag.FlagSet, args []string) error {
	user := flags.Bool("user", false, "")
	names, err := mixed(flags, args)
	if err != nil {
		return err
	}
	if *user {
		if len(names) > 0 {
			return errors.New("use argos setup --user by itself; project sections cannot change user settings")
		}
		return manageAgents(true, false, nil)
	}
	topic := ""
	if len(names) == 1 {
		topic = names[0]
	}
	if len(names) > 1 || !slices.Contains([]string{"", "skills", "docs", "souei", "agents", "hooks", "ci"}, topic) {
		return errors.New("use: argos setup [skills|docs|souei|agents|hooks|ci]")
	}
	root, err := skillRoot(true)
	if err != nil {
		return err
	}
	if topic == "docs" {
		return setupDocs(root)
	}
	return interactive(root, topic, false, false)
}

// A single plan handles both noninteractive init and the confirmed wizard.
type projectSetup struct {
	root       string
	plan       *setup.Plan
	before     []byte
	config     *config.Config
	opts       config.SetupOptions
	guide      bool
	scan       bool
	enrich     bool
	docPreview []string
	suggested  bool
	agents     []string
	remove     []string
	hooks      bool
	ci         bool
}

func newSetup(root string, init bool) (*projectSetup, error) {
	s := &projectSetup{root: root, plan: setup.New(root)}
	data, err := s.plan.Read(config.FileName)
	if err != nil {
		return nil, err
	}
	s.before = data
	if data == nil {
		data = []byte(projectTemplate)
	} else if init {
		return nil, errors.New("argos.toml already exists. Use: argos setup")
	}
	s.config, err = config.Parse(filepath.Join(root, config.FileName), data)
	return s, err
}

func interactive(root, topic string, init, offer bool) error {
	s, err := newSetup(root, init)
	if err != nil {
		return err
	}
	p := &prompts{input: bufio.NewScanner(os.Stdin)}
	if offer && !p.yes("Open guided setup? No creates only argos.toml.", false) {
		if p.err != nil {
			return endPrompt(p.err)
		}
		return s.apply(nil)
	}
	language, patterns := sources(root)
	fmt.Printf("\nArgos — Project setup\nProject: %s\nLanguage: %s\nEnter keeps the default. Type q to cancel.\n", check.Clean(root), language)
	if topic == "" || topic == "agents" {
		fmt.Println("This changes only this project. To protect agents in every project: argos user setup")
	}
	if topic == "" {
		if err := s.suggestChecks(p); err != nil {
			return endPrompt(err)
		}
	}
	if topic == "" || topic == "skills" {
		fmt.Println("\nSkills — optional, no agent is connected automatically.")
		s.configureSkills(p, patterns)
	}
	if p.err == nil && (topic == "" || topic == "souei") {
		fmt.Println("\nSouei — checks imports without installing any packages.")
		if program, err := souei.Find(root); err == nil {
			fmt.Println("Detected:", check.Clean(program))
		} else {
			fmt.Println(check.Clean(err.Error()))
		}
		current := s.config.Verify != nil && s.config.Verify.Structure
		if enabled := p.yes("Enable Souei structure checks?", current); enabled != current {
			s.opts.Structure = &enabled
		}
	}
	if p.err == nil && (topic == "" || topic == "agents") {
		fmt.Println("\nAgents — only this project. Choose which agents to connect. Enter skips an agent.")
		for _, agent := range agentChoices {
			if filepath.Separator == '\\' && agent.id == "antigravity" {
				continue
			}
			if userHook(agent.id) {
				fmt.Printf("%s: user hook already detected. Skipping project installation.\n", agent.name)
				if !isHome(root) && doctorHook(agent.id, filepath.Join(root, guard.ConnectionFile(agent.id, false))) {
					fmt.Println("Both scopes detected. The global hook also reads this project's argos.toml.")
					if p.yes("Remove the duplicate "+agent.name+" project hook? This can affect other contributors if tracked.", false) {
						s.remove = append(s.remove, agent.id)
					}
				}
				continue
			}
			if doctorHook(agent.id, filepath.Join(root, guard.ConnectionFile(agent.id, false))) {
				fmt.Printf("%s: Argos hook detected. To review or refresh: argos project update --hooks\n", agent.name)
				continue
			}
			if p.yes("Connect "+agent.name+" ("+agentStatus(agent.id)+")?", false) {
				s.agents = append(s.agents, agent.id)
			}
		}
	}
	s.hooks, s.ci = topic == "hooks", topic == "ci"
	if p.err == nil && topic == "" {
		if _, err := os.Lstat(filepath.Join(root, ".git")); err == nil {
			fmt.Println("\nGit — optional checks for commits, pushes and pull requests.")
			// A file that setup would refuse to replace must not cost the other choices.
			s.hooks = !kept(root, func(plan *setup.Plan) error {
				_, err := setup.PlanHooks(plan, root)
				return err
			}) && p.yes("Install commit-msg and pre-push hooks?", false)
			s.ci = !kept(root, func(plan *setup.Plan) error {
				_, err := setup.PlanCI(plan, root, false)
				return err
			}) && p.yes("Create a GitHub Actions workflow using locked npm dependencies?", false)
		}
	}
	if p.err != nil {
		return endPrompt(p.err)
	}
	if !init && s.before == nil && !s.guide && !s.scan && !s.hooks && !s.ci && !s.opts.Changes() && (topic != "" || len(s.agents)+len(s.remove) != 0) {
		// Agent hooks also work without an Argos project configuration.
		s.config = nil
	}
	return s.apply(p)
}

// kept says why a part is not offered: the project already has its own file.
func kept(root string, preview func(*setup.Plan) error) bool {
	var existing setup.Existing
	if !errors.As(preview(setup.New(root)), &existing) {
		return false
	}
	fmt.Println("Kept as it is:", check.Clean(existing.Error()))
	return true
}

// The wizard has dedicated skill and Souei choices. Offer only checks not
// covered by those sections, using the same selection as project update.
func (s *projectSetup) suggestChecks(p *prompts) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	report, err := collectRules(ctx, s.root, s.config, s.before, s.before != nil)
	if err != nil {
		return err
	}
	rules := slices.DeleteFunc(report.Suggestions, func(r ruleSuggestion) bool {
		return r.group() == skillRule || r.group() == analyzerRule
	})
	if len(rules) == 0 {
		return nil
	}
	selected, err := chooseRules(p, rules, 0, "skip")
	if err != nil || len(selected) == 0 {
		return err
	}
	s.opts, s.docPreview, err = selectedRules(p, s.config, rules, 0, selected)
	s.suggested = true
	return err
}

func endPrompt(err error) error {
	if errors.Is(err, errCancel) || errors.Is(err, guard.ErrCancelled) {
		fmt.Println("Cancelled. No changes made.")
		return nil
	}
	return err
}

func (s *projectSetup) configureSkills(p *prompts, source []string) {
	var settings *config.Skills
	if s.config.Guard != nil {
		settings = s.config.Guard.Skills
	}
	enabled := settings != nil && settings.Enabled
	def := "no"
	if enabled {
		def = "yes"
	}
	mode := p.choose("Check skill reads before writes? 1 yes / 2 no / 3 context (both skills, documentation rules and freshness options)", def, "yes", "no", "context")
	if mode == "context" {
		s.configureContext(p, source)
		return
	}
	want := mode == "yes"
	if want {
		if !enabled {
			s.opts.Enabled = &want
		}
		def := "ask"
		var existing []string
		if settings != nil {
			def = settings.OnMissing
			for _, rule := range settings.Require {
				if rule.Name == "argos" {
					existing = rule.Files
				}
			}
		}
		mode := p.choose("Missing read for any skill: 1 ask me / 2 deny until read", def, "ask", "deny")
		if mode != def || settings == nil {
			s.opts.OnMissing = mode
		}
		if existing != nil || settings == nil || len(settings.Require) == 0 ||
			p.yes("Add a write rule for the Argos guide alongside existing rules?", false) {
			s.opts.Files = p.scope(source, existing)
		}
	} else if enabled {
		s.opts.Enabled = &want
	}
	if p.err != nil {
		return
	}
	if s.opts.Files != nil {
		if _, err := skills.Find(s.root, "argos"); errors.Is(err, os.ErrNotExist) {
			fmt.Println("The new rule needs the Argos guide. It will be created with your approval.")
			s.guide = true
			return
		} else if err != nil {
			p.err = err
			return
		}
	}
	s.guide = p.yes("Create or refresh the Argos guide (SKILL.md)?", false)
}

func needsSouei(v *config.Verify) bool {
	return v != nil && (v.Structure || len(v.Reach) != 0 || len(v.Variables) != 0)
}

// Report what the policy says, not whether a particular commit will pass.
// A directory already in HEAD is checked by --all but isn't a new name.
func warnRoot(root string, c *config.Config, file string) {
	if c == nil || c.Verify == nil || strings.HasPrefix(file, ".git/") {
		return
	}
	name := verify.RestrictedRoot(c.Verify.Root, file)
	if name != "" && !setup.Ignored(root, file) {
		fmt.Printf("Warning: verify.root excludes %s. Before adding %s under a new root, keep it local or review the policy. No rules were changed for this file.\n", check.Clean(name), check.Clean(file))
	}
}

// Show only the selected settings. The rest of argos.toml and the agent
// configuration may contain private addresses or credentials.
func (s *projectSetup) apply(p *prompts) error {
	var preview []string
	if s.config != nil {
		data := s.before
		if data == nil {
			data = []byte(projectTemplate)
		}
		opts := s.opts
		oldGuard := s.config.Guard
		addVerify := s.before != nil && s.config.Verify == nil && len(s.docPreview) > 0
		if opts.Changes() {
			var err error
			data, err = config.Configure(data, opts)
			if err != nil {
				return err
			}
			s.config, err = config.Parse(filepath.Join(s.root, config.FileName), data)
			if err != nil {
				return err
			}
		}
		if !bytes.Equal(s.before, data) {
			if err := s.plan.Put(config.FileName, data); err != nil {
				return err
			}
			if s.before == nil {
				preview = append(preview, "Create argos.toml (staged secret detection)")
			} else {
				preview = append(preview, "Update argos.toml")
			}
			if addVerify {
				preview = append(preview, "  Add [verify] (staged secret detection)")
			}
			preview = append(preview, s.docPreview...)
			if !s.scan && s.before != nil {
				guide, err := s.plan.ReadLimit(skills.GeneratedPath, 1<<20)
				if err != nil {
					return err
				}
				s.scan = skills.Scanned(guide) || needsContext(s.config)
				s.guide = s.guide || guide != nil
			}
			if opts.Documentation {
				preview = append(preview, "  skill/documentation: require argos and argos-reconcile before writes to *.md and *.mdx")
			}
			if opts.CheckContext != nil {
				preview = append(preview, fmt.Sprintf("  guard.skills.check_context = %t (Argos skill requirements)", *opts.CheckContext))
			}
			if opts.Structure != nil {
				preview = append(preview, fmt.Sprintf("  verify.structure = %t", *opts.Structure))
				if *opts.Structure {
					if _, err := souei.Find(s.root); err != nil {
						preview = append(preview, "  "+check.Clean(err.Error()))
					}
				} else if v := s.config.Verify; v != nil && (len(v.Reach) > 0 || len(v.Variables) > 0) {
					preview = append(preview, "  Existing reach or variables rules still need Souei.")
				}
			}
			if opts.Enabled != nil {
				preview = append(preview, fmt.Sprintf("  guard.skills.enabled = %t (all skill rules)", *opts.Enabled))
				if *opts.Enabled && oldGuard != nil && oldGuard.Skills != nil && !oldGuard.Skills.Enabled {
					preview = append(preview, reactivatedRules(oldGuard.Skills)...)
				}
			}
			if opts.OnMissing != "" {
				preview = append(preview, "  guard.skills.on_missing = "+opts.OnMissing+" (all skill rules)")
			}
			if opts.Files != nil {
				preview = append(preview, "  skill/argos: check the Argos guide before writes to "+check.Clean(strings.Join(opts.Files, ", ")))
			}
		}
		if s.scan {
			preview = append(preview, contextPreview(s.enrich))
			warnRoot(s.root, s.config, skills.GeneratedPath)
			warnRoot(s.root, s.config, skills.ReconcilePath)
		} else if s.guide {
			doc, err := skills.Generate(s.plan, s.config)
			if err != nil {
				return err
			}
			changed, err := skills.PlanGuide(s.plan, doc, true, true)
			if err != nil {
				return err
			}
			if changed {
				preview = append(preview, "Generate "+skills.GeneratedPath+" from project settings")
				warnRoot(s.root, s.config, skills.GeneratedPath)
			}
		}
	}
	if len(s.agents)+len(s.remove) > 0 || s.hooks || s.ci {
		root, err := projectRoot()
		real, resolveErr := filepath.EvalSymlinks(s.root)
		if err != nil || resolveErr != nil || root != real {
			return errors.New("agent connections, Git hooks and CI require the Git project root; no changes made")
		}
	}
	if len(s.remove) > 0 {
		changes, err := guard.PlanAgents(s.plan, s.root, s.remove, false, guard.RemoveAgent)
		if err != nil {
			return err
		}
		for _, change := range changes.Preview {
			preview = append(preview, check.Clean(change)+" (keep global hook)")
		}
	}
	if len(s.agents) > 0 {
		for _, agent := range s.agents {
			if err := projectAgentCheck(s.root, agent); err != nil {
				return err
			}
			file, changed, err := guard.PlanConnection(s.plan, agent, s.root, true)
			if err != nil {
				return err
			}
			if changed {
				action := "add project hooks"
				if agent == "omp" || agent == "pi" || agent == "opencode" {
					action = "install the Argos approval gate"
				}
				preview = append(preview, "Connect "+agent+" in "+file+" ("+action+")")
				if limit := agentLimit(agent); limit != "" {
					preview = append(preview, limit)
				}
				warnRoot(s.root, s.config, file)
			}
		}
	}
	if (s.hooks || s.ci) && s.config.Verify == nil {
		return errors.New("Git hooks and CI need a [verify] section in argos.toml")
	}
	if s.hooks {
		paths, err := setup.PlanHooks(s.plan, s.root)
		if err != nil {
			return err
		}
		for _, file := range paths {
			preview = append(preview, "Create executable "+check.Clean(file))
			warnRoot(s.root, s.config, file)
		}
		if len(paths) > 0 && !strings.HasPrefix(paths[0], ".git/") {
			preview = append(preview, "  Review before committing: native/global hooks use an absolute path; project npm hooks use a relative launcher.")
		}
	}
	if s.ci {
		changed, err := setup.PlanCI(s.plan, s.root, needsSouei(s.config.Verify))
		if err != nil {
			return err
		}
		if changed {
			preview = append(preview, "Create "+setup.CIPath+" (GitHub Actions: npm ci and verify on branch pushes and pull requests)")
			warnRoot(s.root, s.config, setup.CIPath)
		}
	}
	if len(preview) == 0 {
		fmt.Println("No changes needed.")
		return nil
	}
	var store *setup.Plan
	var id, file string
	if s.suggested {
		id = rand.Text()
		var err error
		store, file, err = reviewStorage(s.root, id)
		if err != nil {
			return err
		}
		preview = append(preview, "Private unencrypted backup of rules and guides only (not integrations): ~/"+file)
		if err := confirmProject("apply", s.root, preview); err != nil {
			return endPrompt(err)
		}
	} else if p != nil && !p.confirm(preview, "Apply these changes?") {
		return endPrompt(p.err)
	}
	for _, agent := range s.agents {
		if err := projectAgentCheck(s.root, agent); err != nil {
			return err
		}
	}
	for _, agent := range s.remove {
		if !userHook(agent) {
			return fmt.Errorf("%s global hook no longer detected; no changes made", agent)
		}
	}
	if s.scan {
		if err := planScan(s.plan, s.root, s.config, s.enrich); err != nil {
			return err
		}
	}
	if store != nil {
		if err := s.plan.PlanSetupBackup(store, file); err != nil {
			return err
		}
		if err := store.Apply(); err != nil {
			return err
		}
		fmt.Println("Undo rules and guides only: argos project restore", id)
	}
	if err := s.plan.Apply(); err != nil {
		return err
	}
	if p == nil {
		fmt.Println("Created argos.toml. Run argos doctor to check setup and argos verify to check staged changes.")
		if s.guide {
			fmt.Println("Wrote " + skills.GeneratedPath + ".")
		}
		if s.opts.Structure != nil && *s.opts.Structure {
			fmt.Println("Structure checks enabled. They need Souei: npm install --save-dev @altvoratech/souei")
		}
	} else {
		fmt.Println("Saved project setup.")
	}
	if s.opts.Files != nil || s.opts.Documentation || s.opts.Enabled != nil && *s.opts.Enabled {
		fmt.Println("Skill checks need a connected agent at the Git root. See: argos setup agents")
	}
	if len(s.agents)+len(s.remove) != 0 {
		fmt.Println("Restart connected agents to load their hooks.")
	}
	return nil
}

func (p *prompts) scope(source, existing []string) []string {
	def := "source"
	choices := []string{"source", "all", "custom"}
	label := "Argos writes: 1 source (" + strings.Join(source, ", ") + ") / 2 all files / 3 custom"
	if existing != nil {
		def = "keep"
		choices = append(choices, "keep")
		label += " / 4 keep (" + check.Clean(strings.Join(existing, ", ")) + ")"
	}
	switch p.choose(label, def, choices...) {
	case "source":
		return source
	case "all":
		return []string{"**"}
	case "custom":
		for p.err == nil {
			patterns := strings.Split(p.line("Comma-separated file patterns (e.g. src/**, tests/*.go):"), ",")
			for i := range patterns {
				patterns[i] = strings.TrimSpace(patterns[i])
			}
			if _, err := glob.Compile(patterns); err == nil {
				return patterns
			}
			fmt.Println("Use relative file patterns, separated by commas.")
		}
	}
	return nil
}
