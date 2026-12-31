package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/guard"
	"github.com/altvoratech/argos/internal/lang"
	"github.com/altvoratech/argos/internal/setup"
	"github.com/altvoratech/argos/internal/skills"
	"github.com/altvoratech/argos/internal/souei"
)

func runDoctor(flags *flag.FlagSet, args []string) error {
	return doctor(flags, args, false)
}

func doctor(flags *flag.FlagSet, args []string, projectOnly bool) error {
	var o options
	user := flags.Bool("user", false, "")
	flags.StringVar(&o.file, "config", "", "")
	flags.StringVar(&o.state, "state", "", "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("doctor takes no positional arguments")
	}
	if *user {
		if projectOnly {
			return errors.New("the project command already fixes the scope; omit --user")
		}
		if o.file != "" || o.state != "" {
			return errors.New("use argos doctor --user without --config or --state")
		}
		home, err := userRoot()
		if err != nil {
			return err
		}
		fmt.Println(lang.T("User agent integrations (all projects). Project hooks shown for comparison only."))
		changes, err := agentUpdates(setup.NewUser(home), home, true)
		doctorAgents(doctorRoot(""), nil, changes.Status, nil)
		if cfg := userMonitoringConfig(); cfg != "" {
			if info, statErr := os.Stat(cfg); statErr == nil && info.Mode().IsRegular() {
				fmt.Println(lang.T("optional monitoring config:"), check.Clean(cfg), lang.T("(separate from account hooks)"))
			}
		}
		if err != nil {
			return err
		}
		if len(changes.Preview) > 0 {
			fmt.Println(lang.T("Review available updates with: argos user update"))
		}
		return nil
	}
	if projectOnly && o.file != "" {
		return errors.New("the project command already fixes the scope; omit --config")
	}

	failed := false
	report := func(name string, ok bool, detail string) {
		status := "ok"
		if !ok {
			status, failed = "error", true
		}
		fmt.Printf("%s %s: %s\n", lang.T(status), lang.Text(name), lang.Text(check.Clean(detail)))
	}
	binary, err := os.Executable()
	if err != nil {
		binary = "cannot locate executable"
	}
	report("Argos", err == nil, fmt.Sprintf("%s (%s/%s) %s", Version, runtime.GOOS, runtime.GOARCH, binary))

	var c *config.Config
	var root string
	explicit := o.file != ""
	if projectOnly {
		projRoot, rootErr := skillRoot(true)
		if rootErr != nil {
			return rootErr
		}
		root = projRoot
		candidate := filepath.Join(projRoot, config.FileName)
		if info, statErr := os.Lstat(candidate); statErr == nil {
			if !info.Mode().IsRegular() {
				report("Config", false, "project argos.toml must be a regular file, not a link or directory")
			} else {
				o.file = candidate
				c, err = o.load()
				if err != nil {
					report("Config", false, "invalid or unreadable file; check it with argos project validate")
				} else {
					report("Config", true, c.Path)
				}
			}
		} else if errors.Is(statErr, os.ErrNotExist) {
			report("Config", false, "no project argos.toml found; run argos project setup")
		} else {
			report("Config", false, "cannot inspect project argos.toml")
		}
	} else {
		c, err = o.load()
		switch {
		case o.file == "":
			report("Config", false, "no argos.toml found; run argos init or choose --config FILE")
		case err != nil:
			// Parse errors can quote arbitrary values from the file.
			label := "Config"
			if !explicit && isUserMonitoringFallback(o.file) {
				label = "Config (user monitoring fallback)"
			}
			report(label, false, "invalid or unreadable file; check it with argos validate")
		case !explicit && isUserMonitoringFallback(c.Path):
			report("Config (user monitoring fallback)", true, c.Path)
		default:
			report("Config", true, c.Path)
		}
		root = doctorRoot(o.file)
	}

	git, supported := doctorGit()
	if c != nil && c.Verify != nil {
		report("Git", supported, git+" (verify needs 2.35 or newer)")
	} else {
		fmt.Println(lang.T("optional Git:"), lang.T(git))
	}
	if c != nil {
		if bad := doctorEnv(c); len(bad) != 0 {
			report("Environment", false, "missing or invalid: "+strings.Join(bad, ", "))
		} else {
			report("Environment", true, "required variables set")
		}
		if c.Notify.Desktop {
			if _, err := exec.LookPath("notify-send"); err != nil {
				report("Desktop", false, "notify-send not found on PATH")
			} else {
				report("Desktop", true, "notify-send on PATH")
			}
		}
		if c.Guard != nil && c.Guard.Skills != nil && c.Guard.Skills.Enabled {
			seen := map[string]bool{}
			for _, rule := range c.Guard.Skills.Require {
				for _, name := range rule.Skills {
					if seen[name] {
						continue
					}
					seen[name] = true
					skill, err := skills.Find(root, name)
					if err != nil {
						report("Skill "+name, false, "missing or invalid project SKILL.md")
					} else {
						report("Skill "+name, true, skill.Path)
					}
				}
			}
		}
		// Only inspect local inputs. Never run Souei to diagnose a guide.
		file, _ := filepath.Abs(c.Path)
		project, _ := filepath.Abs(root)
		if file == filepath.Join(project, config.FileName) && !isHome(project) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			state, err := skills.ContextState(ctx, project, nil)
			if err != nil {
				state = "cannot inspect project context; see: argos docs status"
			}
			if needsContext(c) {
				report("Project context", state == skills.Current, projectContextHint(state, true))
			} else if state != skills.NoContext {
				fmt.Println(lang.T("optional Project context:"), lang.Text(projectContextHint(state, false)))
			}
		}
		if needsSouei(c.Verify) {
			program, err := souei.Find(root)
			if err != nil {
				report("Souei", false, err.Error())
			} else {
				report("Souei", true, program)
			}
		}
	}
	if c != nil || o.state != "" {
		dir, err := o.stateDir(c)
		if err != nil {
			report("State", false, "cannot choose a directory; use --state DIR")
		} else if parent, ok := writableParent(dir); !ok {
			report("State", false, "cannot access a writable directory for "+dir)
		} else if parent != dir {
			report("State", true, dir+" (not created; writable ancestor: "+parent+")")
		} else {
			report("State", true, "writable: "+dir)
		}
	}
	if _, err := os.Lstat(filepath.Join(root, ".git")); err == nil && supported {
		if hooks, err := setup.GitHooks(root); err == nil {
			for _, hook := range hooks {
				fmt.Println(lang.T("optional Git hook:"), lang.Text(check.Clean(hook)))
			}
		} else {
			fmt.Println(lang.T("optional Git hooks: cannot inspect the active directory; check core.hooksPath and the Argos installation"))
		}
		if info, err := os.Lstat(filepath.Join(root, setup.CIPath)); err == nil && info.Mode().IsRegular() {
			fmt.Println(lang.T("optional GitHub Actions:"), setup.CIPath, lang.T("present (not validated)"))
			warnRoot(root, c, setup.CIPath)
		}
	}
	if info, err := os.Lstat(filepath.Join(root, skills.GeneratedPath)); err == nil && info.Mode().IsRegular() {
		warnRoot(root, c, skills.GeneratedPath)
	}
	projStatus, projErr := projectAgentUpdates(root)
	if projErr != nil && len(projStatus) == 0 {
		fmt.Println(lang.T("optional Project hooks: cannot inspect project agent integrations"))
	}
	doctorAgents(root, c, nil, projStatus)
	if failed {
		return errors.New("doctor found unmet requirements")
	}
	return nil
}

func userMonitoringConfig() string {
	dir, err := config.UserDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "argos", config.FileName)
}

func isUserMonitoringFallback(path string) bool {
	cfg := userMonitoringConfig()
	if cfg == "" {
		return false
	}
	a, err1 := filepath.Abs(path)
	b, err2 := filepath.Abs(cfg)
	if err1 != nil || err2 != nil || a != b {
		return false
	}
	if wd, err := os.Getwd(); err == nil {
		if absWD, err := filepath.Abs(wd); err == nil && absWD == filepath.Dir(b) {
			return false
		}
	}
	return true
}

func projectAgentUpdates(root string) (map[string]guard.AgentStatus, error) {
	if isHome(root) {
		return nil, nil
	}
	changes, err := agentUpdates(setup.New(root), root, false)
	return changes.Status, err
}

var gitVersion = regexp.MustCompile(`^git version (([0-9]+)\.([0-9]+)(\.[0-9]+)?)([.\s-]|$)`)

func doctorGit() (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "--version")
	// Do not inherit GIT_TRACE destinations: even --version can write to them.
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return "not found or cannot run", false
	}
	m := gitVersion.FindSubmatch(out)
	if m == nil {
		return "unknown version", false
	}
	major, err1 := strconv.Atoi(string(m[2]))
	minor, err2 := strconv.Atoi(string(m[3]))
	return string(m[1]), err1 == nil && err2 == nil && (major > 2 || major == 2 && minor >= 35)
}

// Never print a value, or a pasted address in place of a variable name.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func doctorEnv(c *config.Config) []string {
	var bad []string
	check := func(name string, http bool) {
		if name == "" {
			return
		}
		value, err := config.Env(name)
		if err != nil || http && config.CheckURL(value) != nil {
			if !envName.MatchString(name) {
				name = "invalid variable name"
			}
			if !slices.Contains(bad, name) {
				bad = append(bad, name)
			}
		}
	}
	check(c.Notify.WebhookEnv, true)
	for _, h := range c.HTTP {
		check(h.URLEnv, true)
	}
	for _, p := range c.Postgres {
		check(p.URLEnv, false)
	}
	for _, j := range c.Jobs {
		check(j.URLEnv, false)
	}
	if c.Verify != nil {
		for _, r := range c.Verify.Target {
			check(r.Env, false)
		}
	}
	return bad
}

// Check access without creating state, even a temporary file or a lock.
func writableParent(dir string) (string, bool) {
	for {
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) && filepath.Dir(dir) != dir {
			dir = filepath.Dir(dir)
			continue
		}
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			info, err = os.Stat(dir) // A dangling link is not a creatable directory.
		}
		return dir, err == nil && info.IsDir() && writableDirectory(dir)
	}
}

// Find project hooks and dependencies even when invoked below the root, or
// before the first Git commit. Outside Git use the configuration's directory.
func doctorRoot(file string) string {
	dir, err := os.Getwd()
	if err != nil {
		return filepath.Dir(file)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return filepath.Dir(file)
}

func userHook(agent string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	return doctorHook(agent, filepath.Join(home, guard.ConnectionFile(agent, true)))
}

func doctorAgents(root string, c *config.Config, userStatus, projectStatus map[string]guard.AgentStatus) {
	home := isHome(root)
	outdatedProject := false
	for _, choice := range agentChoices {
		agent := choice.id
		install := agentStatus(agent)
		project := guard.ConnectionFile(agent, false)
		var hooks []string
		hasProject := !home && doctorHook(agent, filepath.Join(root, project))
		if hasProject {
			hooks = append(hooks, lang.T("project"))
			warnRoot(root, c, project)
		}
		state := userStatus[agent]
		if state == guard.Current || state == guard.Outdated || (state == "" || state == guard.Review) && userHook(agent) {
			hooks = append(hooks, lang.T("user"))
		}
		detail := lang.T("no Argos hook detected")
		if len(hooks) > 0 {
			detail = lang.T("Argos hook:") + " " + strings.Join(hooks, ", ")
		}
		if state != "" {
			detail += "; " + lang.T("user") + ": " + lang.T(string(state))
		}
		if pState := projectStatus[agent]; pState != "" && (hasProject || pState == guard.Outdated || pState == guard.Review) {
			detail += "; " + lang.T("project") + ": " + lang.T(string(pState))
			if pState == guard.Outdated {
				outdatedProject = true
			}
		}
		fmt.Printf(lang.T("optional %s: %s; %s\n"), agent, lang.T(install), detail)
		if limit := agentLimit(agent); limit != "" {
			fmt.Println("  " + lang.T(limit) + " " + lang.T("File detection does not verify runtime activation."))
		}
		if len(hooks) == 2 {
			fmt.Printf(lang.T("Warning: both project and user hooks for %s may cause duplicate prompts. Run argos project setup agents to review removing the project hook. The global hook reads project rules.\n"), agent)
		}
	}
	if outdatedProject {
		fmt.Println(lang.T("Refresh outdated project hooks with: argos project update --hooks"))
	}
}

// Detect the hook installed by connect, not merely a settings file. Never
// evaluate an extension or echo an agent's commands or other settings.
func doctorHook(agent, path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	switch agent {
	case "antigravity":
		return guard.AntigravityInstalled(data)
	case "opencode":
		header, _, _ := bytes.Cut(data, []byte("\n"))
		return bytes.Equal(bytes.TrimSuffix(header, []byte("\r")), []byte("// Created by: argos connect opencode"))
	case "omp", "pi":
		return bytes.Contains(data, []byte("// Created by: argos connect "+agent)) && bytes.Contains(data, []byte(`"tool_call"`))
	case "claude":
		return guard.HasClaudeHook(data)
	}
	return false
}
