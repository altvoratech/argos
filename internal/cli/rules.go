package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/docscan"
	"github.com/altvoratech/argos/internal/setup"
	"github.com/altvoratech/argos/internal/skills"
	"github.com/altvoratech/argos/internal/souei"
	"github.com/altvoratech/argos/internal/verify"
)

type ruleSuggestion struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
	Reason  string `json:"reason"`
	TOML    string `json:"toml"`
	Note    string `json:"note,omitempty"`

	isSkill bool
	apply   func(*config.SetupOptions)
}

type rulesReport struct {
	Project            string           `json:"project"`
	ConfigExists       bool             `json:"config_exists"`
	Suggestions        []ruleSuggestion `json:"suggestions"`
	Skipped            []string         `json:"skipped,omitempty"`
	UnconfiguredSkills []string         `json:"unconfigured_skills,omitempty"`
}

var (
	localeJSON    = regexp.MustCompile(`^[a-z]{2,3}(?:[-_][a-z]{2,4})?\.json$`)
	validRuleName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

func runRules(flags *flag.FlagSet, args []string) error {
	asJSON := flags.Bool("json", false, "")
	asTOML := flags.Bool("toml", false, "")
	apply := flags.Bool("apply", false, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("rules takes no positional arguments. See: argos help project rules")
	}
	modes := 0
	for _, set := range []bool{*asJSON, *asTOML, *apply} {
		if set {
			modes++
		}
	}
	if modes > 1 {
		return errors.New("use only one of --json, --toml and --apply")
	}
	root, err := skillRoot(true)
	if err != nil {
		return err
	}
	if isHome(root) {
		return errors.New("choose a project outside your home directory root. For account hooks: argos user")
	}
	plan := setup.New(root)
	data, err := plan.ReadLimit(config.FileName, 2<<20)
	if err != nil {
		return err
	}
	hasConfig := data != nil
	base := data
	if !hasConfig {
		base = []byte(projectTemplate)
	}
	c, err := config.Parse(filepath.Join(root, config.FileName), base)
	if err != nil {
		return errors.New("invalid project configuration; run argos project validate")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	report, err := collectRules(ctx, root, c, data, hasConfig)
	if err != nil {
		return err
	}
	switch {
	case *asJSON:
		return writeJSON(os.Stdout, report, "  ")
	case *asTOML:
		return printRulesTOML(report)
	case *apply:
		return applyRuleSuggestions(plan, root, c, base, report)
	default:
		printRules(report)
		return nil
	}
}

func collectRules(ctx context.Context, root string, c *config.Config, raw []byte, hasConfig bool) (rulesReport, error) {
	changes, err := docscan.Changes(ctx, root, "")
	if err != nil {
		return rulesReport{Project: c.Name, ConfigExists: hasConfig, Suggestions: []ruleSuggestion{}}, err
	}
	installed, err := skills.List(root)
	if err != nil {
		return rulesReport{Project: c.Name, ConfigExists: hasConfig, Suggestions: []ruleSuggestion{}}, err
	}
	return collectRulesFrom(root, c, raw, hasConfig, changes, installed)
}

func collectRulesFrom(root string, c *config.Config, raw []byte, hasConfig bool, changes docscan.ChangeSet, installed []skills.Skill) (rulesReport, error) {
	report := rulesReport{
		Project:      c.Name,
		ConfigExists: hasConfig,
		Suggestions:  []ruleSuggestion{},
	}
	current := c.Verify
	if current == nil {
		current = &config.Verify{}
	}
	untracked := make(map[string]bool, len(changes.Untracked))
	for _, file := range changes.Untracked {
		untracked[file] = true
	}

	docs, skipped, err := suggestDocRulesQuiet(changes, current)
	if err != nil {
		return report, err
	}
	report.Skipped = skipped
	if len(docs.Root) != 0 {
		roots := slices.Clone(docs.Root)
		report.Suggestions = append(report.Suggestions, ruleSuggestion{
			ID:      "verify.root",
			Kind:    "verify",
			Summary: fmt.Sprintf("root = [%s]", quoteList(roots)),
			Reason:  rootReason(roots),
			TOML:    fmt.Sprintf("[verify]\nroot = [%s]", quoteList(roots)),
			apply:   func(o *config.SetupOptions) { o.Root = roots },
		})
	}
	if len(docs.Required) != 0 {
		req := slices.Clone(docs.Required)
		report.Suggestions = append(report.Suggestions, ruleSuggestion{
			ID:      "verify.required",
			Kind:    "verify",
			Summary: fmt.Sprintf("required = [%s]", quoteList(req)),
			Reason:  "keep conventional project documents in Git",
			TOML:    fmt.Sprintf("[verify]\nrequired = [%s]", quoteList(req)),
			apply:   func(o *config.SetupOptions) { o.Required = req },
		})
	}
	if !current.Links && !config.HasSetting(raw, "verify", "links") && hasMarkdown(changes.Paths, untracked) {
		on := true
		report.Suggestions = append(report.Suggestions, ruleSuggestion{
			ID:      "verify.links",
			Kind:    "verify",
			Summary: "links = true",
			Reason:  "Markdown files present; check local links against Git",
			TOML:    "[verify]\nlinks = true",
			apply:   func(o *config.SetupOptions) { o.Links = &on },
		})
	}
	if !current.Structure && !config.HasSetting(raw, "verify", "structure") {
		if _, err := souei.Find(root); err == nil {
			on := true
			report.Suggestions = append(report.Suggestions, ruleSuggestion{
				ID:      "verify.structure",
				Kind:    "verify",
				Summary: "structure = true",
				Reason:  "optional: require the installed Souei analyzer for verification",
				TOML:    "[verify]\nstructure = true",
				apply:   func(o *config.SetupOptions) { o.Structure = &on },
			})
		}
	}
	for _, r := range docs.Together {
		rule := r
		reason := "paired README translation"
		if rule.Name == "changelog" {
			reason = "source files paired with CHANGELOG"
		}
		report.Suggestions = append(report.Suggestions, ruleSuggestion{
			ID:      "verify.together/" + rule.Name,
			Kind:    "verify",
			Summary: fmt.Sprintf("when [%s] require [%s]", quoteList(rule.When), quoteList(rule.Require)),
			Reason:  reason,
			TOML:    formatTogetherTOML(rule),
			apply:   func(o *config.SetupOptions) { o.Together = append(o.Together, rule) },
		})
	}

	localeSuggestions, localeNotes, err := suggestLocaleRules(root, changes.Git, changes.Paths, untracked, current.SameKeys)
	if err != nil {
		return report, err
	}
	report.Suggestions = append(report.Suggestions, localeSuggestions...)
	report.Skipped = append(report.Skipped, localeNotes...)

	cmdSuggestions, cmdNotes, err := suggestCommandRules(root, changes.Paths, untracked, current.Command)
	if err != nil {
		return report, err
	}
	report.Suggestions = append(report.Suggestions, cmdSuggestions...)
	report.Skipped = append(report.Skipped, cmdNotes...)

	skillSuggestions, unconfigured, skillNotes := suggestSkillRules(changes.Paths, untracked, c, installed)
	report.Suggestions = append(report.Suggestions, skillSuggestions...)
	report.UnconfiguredSkills = unconfigured
	report.Skipped = append(report.Skipped, skillNotes...)
	slices.SortStableFunc(report.Suggestions, func(a, b ruleSuggestion) int { return a.group() - b.group() })
	return report, nil
}

func rootReason(roots []string) string {
	if slices.ContainsFunc(roots, func(name string) bool { return strings.HasSuffix(name, "/") }) {
		return "restrict new top-level files and directories"
	}
	return "restrict new top-level files; directories remain unrestricted"
}

func hasMarkdown(paths []string, untracked map[string]bool) bool {
	for _, p := range paths {
		if untracked[p] {
			continue
		}
		ext := path.Ext(p)
		if ext == ".md" || ext == ".mdx" {
			return true
		}
	}
	return false
}

// Suggest [[verify.same_keys]] only for directories where every tracked JSON
// file (at least two) matches a locale code and parses as a bounded regular
// JSON object, avoiding false positives on manifests, arrays or broken files.
func suggestLocaleRules(root string, isGit bool, paths []string, untracked map[string]bool, existing []config.SameKeys) ([]ruleSuggestion, []string, error) {
	if existing != nil && len(existing) == 0 {
		return nil, []string{"Skipped verify.same_keys: explicitly empty."}, nil
	}
	type dirInfo struct {
		total, locale int
		files         []string
	}
	dirs := map[string]*dirInfo{}
	for _, file := range paths {
		if untracked[file] || strings.ToLower(path.Ext(file)) != ".json" {
			continue
		}
		if strings.ContainsAny(file, `*?[]{}!\`) || strings.IndexFunc(file, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			continue
		}
		dir := path.Dir(file)
		info := dirs[dir]
		if info == nil {
			info = &dirInfo{}
			dirs[dir] = info
		}
		info.total++
		if localeJSON.MatchString(strings.ToLower(path.Base(file))) {
			info.locale++
			info.files = append(info.files, file)
		}
	}
	usedNames := map[string]bool{}
	for _, r := range existing {
		usedNames[r.Name] = true
	}
	var out []ruleSuggestion
	var notes []string
	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		info := dirs[dir]
		if info.locale < 2 || info.total != info.locale {
			continue
		}
		if dir != "." {
			if _, count, err := verify.Redact(dir); err != nil {
				return nil, nil, err
			} else if count != 0 {
				continue
			}
		}
		covered := false
		for _, r := range existing {
			if r.FileSet.Any(info.files) {
				covered = true
				break
			}
		}
		if covered {
			continue
		}
		if isGit && dirHasUncheckedJSON(root, dir, info.files) {
			notes = append(notes, fmt.Sprintf("Skipped verify.same_keys/%s: directory contains tracked JSON files that are not regular locale objects.", localeRuleName(dir, usedNames)))
			continue
		}
		valid := true
		for _, file := range info.files {
			// Use a fresh Plan per file so validated bytes are not retained in memory.
			data, err := readManifest(setup.New(root), root, file, 1<<20)
			if err != nil || data == nil {
				valid = false
				break
			}
			var obj map[string]any
			if json.Unmarshal(data, &obj) != nil || obj == nil {
				valid = false
				break
			}
		}
		if !valid {
			notes = append(notes, fmt.Sprintf("Skipped verify.same_keys/%s: candidate files are not all bounded regular JSON objects.", localeRuleName(dir, usedNames)))
			continue
		}
		// A slashless literal also matches nested files. Preserve case on disk:
		// a lowercase wildcard cannot cover a mixed-case directory.
		var files []string
		if dir == "." {
			for _, file := range info.files {
				files = append(files, "./"+file)
			}
		} else if slices.ContainsFunc(info.files, func(f string) bool { return path.Ext(f) != ".json" }) {
			files = info.files
		} else {
			files = []string{dir + "/*.json"}
		}
		name := localeRuleName(dir, usedNames)
		usedNames[name] = true
		rule := config.SameKeys{Name: name, Files: files}
		out = append(out, ruleSuggestion{
			ID:      "verify.same_keys/" + name,
			Kind:    "verify",
			Summary: fmt.Sprintf("files = [%s]", quoteList(rule.Files)),
			Reason:  fmt.Sprintf("%d locale JSON files share this directory", info.locale),
			TOML:    formatSameKeysTOML(rule),
			apply:   func(o *config.SetupOptions) { o.SameKeys = append(o.SameKeys, rule) },
		})
	}
	return out, notes, nil
}

// dirHasUncheckedJSON checks the Git index for direct JSON entries that
// docscan omitted (for example, tracked symlinks or deleted files), failing
// closed if Git cannot be inspected.
func dirHasUncheckedJSON(root, dir string, verified []string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "--no-pager", "--no-optional-locks", "-c", "core.fsmonitor=false", "ls-files", "-z", "--", dir)
	cmd.Dir, cmd.WaitDelay = root, time.Second
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_TRACE") && !strings.HasPrefix(v, "GIT_LITERAL_PATHSPECS=") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_LITERAL_PATHSPECS=1")
	out, err := cmd.Output()
	if err != nil {
		return true
	}
	known := make(map[string]bool, len(verified))
	for _, f := range verified {
		known[f] = true
	}
	for entry := range strings.SplitSeq(string(out), "\x00") {
		if entry == "" || path.Dir(entry) != dir || strings.ToLower(path.Ext(entry)) != ".json" {
			continue
		}
		if !known[entry] {
			return true
		}
	}
	return false
}

func localeRuleName(dir string, used map[string]bool) string {
	candidates := []string{"locales"}
	if dir != "." {
		base := sanitizeRuleName(path.Base(dir))
		full := sanitizeRuleName(strings.ReplaceAll(dir, "/", "-"))
		candidates = []string{base, full, "locales"}
	}
	for _, name := range candidates {
		if validRuleName.MatchString(name) && !used[name] {
			return name
		}
	}
	for i := 2; ; i++ {
		name := fmt.Sprintf("locales-%d", i)
		if !used[name] {
			return name
		}
	}
}

func sanitizeRuleName(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if unicode.IsLetter(r) && r < 128 || unicode.IsDigit(r) && r < 128 || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), ".-_")
}

// Detect conventional verification commands from manifests without echoing
// script bodies from package.json.
func suggestCommandRules(root string, paths []string, untracked map[string]bool, existing []config.Command) ([]ruleSuggestion, []string, error) {
	if existing != nil && len(existing) == 0 {
		return nil, []string{"Skipped verify.command: explicitly empty."}, nil
	}
	hasTracked := func(name string) bool {
		_, ok := slices.BinarySearch(paths, name)
		return ok && !untracked[name]
	}
	plan := setup.New(root)
	usedNames := map[string]bool{}
	usedRuns := map[string]bool{}
	addRun := func(cmd string) {
		trimmed, ok := normalizeSingleLineCmd(cmd)
		if !ok {
			return
		}
		usedRuns[trimmed] = true
		if isFullGoTest(trimmed) {
			usedRuns["go test ./..."] = true
		}
		for _, pm := range []string{"npm", "pnpm", "yarn", "bun"} {
			scripts := []string{"test"}
			if pm != "npm" {
				scripts = append(scripts, "lint", "typecheck")
			}
			for _, script := range scripts {
				if trimmed == pm+" "+script {
					usedRuns[pm+" run "+script] = true
				} else if trimmed == pm+" run "+script {
					usedRuns[pm+" "+script] = true
				}
			}
		}
	}
	for _, r := range existing {
		usedNames[r.Name] = true
		addRun(r.Run)
	}
	var out []ruleSuggestion
	var notes []string
	add := func(rule config.Command, reason string) {
		trimmed, ok := normalizeSingleLineCmd(rule.Run)
		if usedNames[rule.Name] || ok && usedRuns[trimmed] {
			return
		}
		usedNames[rule.Name] = true
		addRun(rule.Run)
		out = append(out, ruleSuggestion{
			ID:      "verify.command/" + rule.Name,
			Kind:    "verify",
			Summary: fmt.Sprintf("run = %q%s", rule.Run, commandScopeSummary(rule)),
			Reason:  reason,
			TOML:    formatCommandTOML(rule),
			apply:   func(o *config.SetupOptions) { o.Commands = append(o.Commands, rule) },
		})
	}
	if hasTracked("go.mod") {
		add(config.Command{Name: "go-vet", Run: "go vet ./...", Files: []string{"*.go"}}, "go.mod present")
		add(config.Command{Name: "go-test", Run: "go test ./...", On: []string{"push"}, Files: []string{"*.go"}}, "go.mod present (runs on push)")
	}
	if hasTracked("package.json") {
		data, err := readManifest(plan, root, "package.json", 1<<20)
		if err != nil || data == nil {
			notes = append(notes, "Skipped package.json commands: manifest unreadable as a bounded regular file.")
		} else {
			var manifest struct{ Scripts map[string]string }
			if json.Unmarshal(data, &manifest) == nil && len(manifest.Scripts) > 0 {
				pm := detectPackageManager(hasTracked)
				for _, spec := range []struct {
					name   string
					on     []string
					reason string
				}{
					{"lint", nil, "package.json defines a lint script"},
					{"typecheck", nil, "package.json defines a typecheck script"},
					{"test", []string{"push"}, "package.json defines a test script (runs on push)"},
				} {
					body := strings.TrimSpace(manifest.Scripts[spec.name])
					if body == "" || spec.name == "test" && strings.Contains(strings.ToLower(body), "no test specified") {
						continue
					}
					add(config.Command{Name: spec.name, Run: pm + " run " + spec.name, On: spec.on}, spec.reason)
				}
			}
		}
	}
	return out, notes, nil
}

// normalizeSingleLineCmd collapses horizontal whitespace in a single-line
// command while rejecting embedded newlines that separate shell commands.
func normalizeSingleLineCmd(cmd string) (string, bool) {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n") {
		return "", false
	}
	return strings.Join(strings.Fields(trimmed), " "), true
}

// isFullGoTest reports whether cmd runs the full "./..." Go test suite
// without test filters, build tags, or shell operators.
func isFullGoTest(cmd string) bool {
	if strings.ContainsAny(cmd, ";&|<>()$`'\"\\\r\n") {
		return false
	}
	fields := strings.Fields(cmd)
	if len(fields) < 3 || fields[0] != "go" || fields[1] != "test" {
		return false
	}
	sawAll := false
	for i := 2; i < len(fields); i++ {
		tok := fields[i]
		if tok == "./..." {
			if sawAll {
				return false
			}
			sawAll = true
			continue
		}
		if !strings.HasPrefix(tok, "-") || tok == "-" || tok == "--" || strings.HasPrefix(tok, "---") {
			return false
		}
		name := strings.TrimPrefix(strings.TrimPrefix(tok, "-"), "-")
		name, val, hasEq := strings.Cut(name, "=")
		switch name {
		case "v", "test.v", "race", "cover", "json", "failfast", "test.failfast", "fullpath", "test.fullpath", "trimpath":
			if hasEq && val != "true" && val != "false" {
				return false
			}
		case "mod":
			if !hasEq {
				if i+1 >= len(fields) || strings.HasPrefix(fields[i+1], "-") {
					return false
				}
				i++
				val = fields[i]
			}
			if val != "readonly" {
				return false
			}
		case "count", "test.count", "timeout", "test.timeout", "p", "parallel", "test.parallel",
			"cpu", "test.cpu", "covermode", "coverprofile", "test.coverprofile", "coverpkg", "shuffle", "test.shuffle":
			if !hasEq {
				if i+1 >= len(fields) || strings.HasPrefix(fields[i+1], "-") {
					return false
				}
				i++
				val = fields[i]
			}
			if val == "" {
				return false
			}
			if name == "count" || name == "test.count" {
				if n, err := strconv.Atoi(val); err != nil || n < 1 {
					return false
				}
			}
		default:
			return false
		}
	}
	return sawAll
}

func readManifest(plan *setup.Plan, root, name string, maxBytes int64) ([]byte, error) {
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	info, err := dir.Lstat(name)
	if errors.Is(err, os.ErrNotExist) || err == nil && (!info.Mode().IsRegular() || info.Size() > maxBytes) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := plan.ReadLimit(name, maxBytes)
	if errors.Is(err, setup.ErrTooLarge) {
		return nil, nil
	}
	return data, err
}

func detectPackageManager(hasTracked func(string) bool) string {
	for _, lock := range []struct{ file, pm string }{
		{"pnpm-lock.yaml", "pnpm"},
		{"yarn.lock", "yarn"},
		{"bun.lock", "bun"},
		{"bun.lockb", "bun"},
	} {
		if hasTracked(lock.file) {
			return lock.pm
		}
	}
	return "npm"
}

func sourcesFrom(paths []string, untracked map[string]bool) (string, []string) {
	var languages, files []string
	for _, kind := range sourceManifests {
		if _, ok := slices.BinarySearch(paths, kind.file); !ok || untracked[kind.file] || slices.Contains(languages, kind.name) {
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

func markdownOnlyFiles(patterns []string) bool {
	if len(patterns) == 0 {
		return false
	}
	for _, p := range patterns {
		ext := strings.ToLower(path.Ext(p))
		if ext != ".md" && ext != ".mdx" && ext != ".markdown" {
			return false
		}
	}
	return true
}

func suggestSkillRules(paths []string, untracked map[string]bool, c *config.Config, installed []skills.Skill) ([]ruleSuggestion, []string, []string) {
	if len(installed) == 0 {
		return nil, nil, nil
	}
	hasSkill := map[string]bool{}
	for _, s := range installed {
		hasSkill[s.Name] = true
	}
	var existing []config.RequireSkill
	enabled := false
	explicitEmpty := false
	if c.Guard != nil && c.Guard.Skills != nil {
		existing = c.Guard.Skills.Require
		enabled = c.Guard.Skills.Enabled
		explicitEmpty = existing != nil && len(existing) == 0
	}
	referenced := map[string]bool{}
	hasArgosRule, hasDocsRule := false, false
	for _, r := range existing {
		if slices.Contains(r.Skills, "argos") && slices.Contains(r.On, "write") && !markdownOnlyFiles(r.Files) {
			hasArgosRule = true
		}
		for _, name := range r.Skills {
			referenced[name] = true
		}
		if slices.Contains(r.Skills, "argos") && slices.Contains(r.Skills, "argos-reconcile") &&
			slices.Contains(r.On, "write") && r.FileSet.Match("README.md") && r.FileSet.Match("README.mdx") {
			hasDocsRule = true
		}
	}
	var unconfigured []string
	for _, s := range installed {
		if s.Name == "argos" || s.Name == "argos-reconcile" || referenced[s.Name] {
			continue
		}
		unconfigured = append(unconfigured, s.Name)
	}
	if explicitEmpty {
		return nil, unconfigured, []string{"Skipped guard.skills.require: explicitly empty."}
	}
	note := ""
	if !enabled {
		note = "requires guard.skills.enabled = true"
	}
	var out []ruleSuggestion
	var skipped []string
	for _, r := range existing {
		if hasSkill["argos"] && r.Name == "argos" && !hasArgosRule {
			skipped = append(skipped, "Skipped source requirement: review the custom guard.skills.require/argos rule.")
			hasArgosRule = true
		}
		if hasSkill["argos-reconcile"] && r.Name == "documentation" && !hasDocsRule {
			skipped = append(skipped, "Skipped documentation requirement: review the custom guard.skills.require/documentation rule.")
			hasDocsRule = true
		}
	}
	if hasSkill["argos"] && !hasArgosRule {
		if lang, patterns := sourcesFrom(paths, untracked); lang != "not detected" {
			rule := config.RequireSkill{Name: "argos", Files: patterns, Skills: []string{"argos"}, On: []string{"write"}}
			out = append(out, ruleSuggestion{
				ID:      "guard.skills.require/argos",
				Kind:    "guard",
				Summary: fmt.Sprintf("write on [%s] requires [\"argos\"]", quoteList(rule.Files)),
				Reason:  fmt.Sprintf("argos skill installed (%s detected)", lang),
				TOML:    formatSkillRuleTOML(rule),
				Note:    note,
				isSkill: true,
				apply:   func(o *config.SetupOptions) { o.SkillRequires = append(o.SkillRequires, rule) },
			})
		}
	}
	if hasSkill["argos"] && hasSkill["argos-reconcile"] && !hasDocsRule {
		rule := config.RequireSkill{Name: "documentation", Files: []string{"*.md", "*.mdx"}, Skills: []string{"argos", "argos-reconcile"}, On: []string{"write"}}
		out = append(out, ruleSuggestion{
			ID:      "guard.skills.require/documentation",
			Kind:    "guard",
			Summary: `write on ["*.md", "*.mdx"] requires ["argos", "argos-reconcile"]`,
			Reason:  "argos and argos-reconcile skills installed",
			TOML:    formatSkillRuleTOML(rule),
			Note:    note,
			isSkill: true,
			apply:   func(o *config.SetupOptions) { o.SkillRequires = append(o.SkillRequires, rule) },
		})
	}
	return out, unconfigured, skipped
}

func commandScopeSummary(r config.Command) string {
	events, files := "commit, push, range", "all files"
	if len(r.On) > 0 {
		events = strings.Join(r.On, ", ")
	}
	if len(r.Files) > 0 {
		files = strings.Join(r.Files, ", ")
	}
	return " (" + events + "; " + files + ")"
}

func quoteList(items []string) string {
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = strconv.Quote(s)
	}
	return strings.Join(out, ", ")
}

func formatTogetherTOML(r config.Together) string {
	return fmt.Sprintf("[[verify.together]]\nname = %s\nwhen = [%s]\nrequire = [%s]",
		strconv.Quote(r.Name), quoteList(r.When), quoteList(r.Require))
}

func formatSameKeysTOML(r config.SameKeys) string {
	return fmt.Sprintf("[[verify.same_keys]]\nname = %s\nfiles = [%s]",
		strconv.Quote(r.Name), quoteList(r.Files))
}

func formatCommandTOML(r config.Command) string {
	lines := []string{
		"[[verify.command]]",
		"name = " + strconv.Quote(r.Name),
		"run = " + strconv.Quote(r.Run),
	}
	if len(r.On) > 0 {
		lines = append(lines, "on = ["+quoteList(r.On)+"]")
	}
	if len(r.Files) > 0 {
		lines = append(lines, "files = ["+quoteList(r.Files)+"]")
	}
	return strings.Join(lines, "\n")
}

func formatSkillRuleTOML(r config.RequireSkill) string {
	return fmt.Sprintf("[[guard.skills.require]]\nname = %s\nfiles = [%s]\nskills = [%s]\non = [%s]",
		strconv.Quote(r.Name), quoteList(r.Files), quoteList(r.Skills), quoteList(r.On))
}

const (
	staticRule = iota
	skillRule
	analyzerRule
	commandRule
)

func (s ruleSuggestion) group() int {
	switch {
	case s.isSkill:
		return skillRule
	case s.ID == "verify.structure":
		return analyzerRule
	case strings.HasPrefix(s.ID, "verify.command/"):
		return commandRule
	default:
		return staticRule
	}
}

func showSuggestions(rules []ruleSuggestion, offset int) {
	last := -1
	for i, s := range rules {
		if group := s.group(); group != last {
			last = group
			switch group {
			case staticRule:
				fmt.Println("\nSuggested Git checks (static)")
			case skillRule:
				fmt.Println("\nOptional skill requirements")
			case analyzerRule:
				fmt.Println("\nOptional integration — requires Souei during verification")
			case commandRule:
				fmt.Println("\nOptional commands — run on working files and may have side effects. Review scripts first.")
			}
		}
		fmt.Printf("  %d. %s  %s\n", offset+i+1, s.ID, check.Clean(s.Summary))
		fmt.Printf("     %s\n", check.Clean(s.Reason))
		if s.Note != "" {
			fmt.Printf("     %s\n", check.Clean(s.Note))
		}
	}
}

func printRules(report rulesReport) {
	if len(report.Suggestions) == 0 {
		fmt.Println("No new rule suggestions.")
	} else {
		fmt.Printf("Suggested rules for %s (%d):\n", check.Clean(report.Project), len(report.Suggestions))
		if !report.ConfigExists {
			fmt.Println("No argos.toml yet. Applying rules creates one with staged secret detection.")
		}
		showSuggestions(report.Suggestions, 0)
		fmt.Println("\nApply interactively: argos project rules --apply")
		fmt.Println("Export proposals:    argos project rules --toml or --json")
	}
	if len(report.UnconfiguredSkills) > 0 {
		fmt.Printf("Unconfigured project skills (define file patterns manually): %s\n", check.Clean(strings.Join(report.UnconfiguredSkills, ", ")))
	}
	for _, msg := range report.Skipped {
		fmt.Println(check.Clean(msg))
	}
}

// Build a standalone document from suggestions only. Never print existing
// project settings, and never concatenate repeated [verify] headers.
func printRulesTOML(report rulesReport) error {
	if len(report.Suggestions) == 0 {
		fmt.Println("# No new rule suggestions.")
		return nil
	}
	var opts config.SetupOptions
	for _, s := range report.Suggestions {
		s.apply(&opts)
	}
	data, err := config.Configure([]byte(projectTemplate), opts)
	if err != nil {
		return err
	}
	fmt.Println("# Suggestions only. Review before merging; commands may have side effects.")
	if len(opts.SkillRequires) > 0 {
		fmt.Println("# Skill requirements need guard.skills.enabled = true.")
	}
	_, err = os.Stdout.Write(data)
	return err
}

// Numbers are shared with existing items on the update screen. Bulk selection
// must never opt into an analyzer, a command, or an agent restriction.
func chooseRules(p *prompts, rules []ruleSuggestion, offset int, def string) (map[int]bool, error) {
	showSuggestions(rules, offset)
	label := "Select numbers (e.g. 1 3"
	if len(rules) != 0 && rules[0].group() == staticRule {
		label += ", all = new static Git checks only"
	}
	choice := p.line(label + "; q cancels) [" + def + "]:")
	if p.err != nil {
		return nil, p.err
	}
	selected := make(map[int]bool)
	if choice == "" {
		return selected, nil
	}
	if strings.EqualFold(choice, "all") {
		for i, s := range rules {
			if s.group() == staticRule {
				selected[offset+i] = true
			}
		}
	} else {
		for _, tok := range strings.Fields(strings.ReplaceAll(choice, ",", " ")) {
			n, err := strconv.Atoi(tok)
			if err != nil || n < 1 || n > offset+len(rules) {
				return nil, errors.New("invalid selection; nothing changed")
			}
			selected[n-1] = true
		}
	}
	if len(selected) == 0 {
		if strings.EqualFold(choice, "all") {
			fmt.Println("No new static Git checks. Other suggestions require individual selection.")
			return nil, errCancel
		}
		return nil, errors.New("invalid selection; nothing changed")
	}
	return selected, nil
}

func selectedRules(p *prompts, c *config.Config, rules []ruleSuggestion, offset int, selected map[int]bool) (config.SetupOptions, []string, error) {
	var opts config.SetupOptions
	var preview []string
	for i, s := range rules {
		if !selected[offset+i] {
			continue
		}
		s.apply(&opts)
		preview = append(preview, "  "+s.ID+": "+check.Clean(s.Summary))
	}
	if len(opts.Commands) > 0 {
		preview = append(preview, "  Commands run on working files, not the Git snapshot. They can modify files or contact services.")
	}
	if opts.Structure != nil {
		preview = append(preview, "  Verification will require the installed Souei analyzer.")
	}
	if len(opts.SkillRequires) != 0 {
		settings := &config.Skills{OnMissing: "ask"}
		if c.Guard != nil && c.Guard.Skills != nil {
			settings = c.Guard.Skills
		}
		if !settings.Enabled {
			reactivate := reactivatedRules(settings)
			for _, line := range reactivate {
				fmt.Println(line)
			}
			if p.yes("Enable ALL skill requirements (on_missing = "+settings.OnMissing+")?", false) {
				on := true
				opts.Enabled = &on
				preview = append(preview, "  Enable ALL skill requirements (on_missing = "+settings.OnMissing+")")
				preview = append(preview, reactivate...)
			} else {
				preview = append(preview, "  Skill requirements remain inactive.")
			}
		}
	}
	return opts, preview, p.err
}

func reactivatedRules(settings *config.Skills) []string {
	var lines []string
	for _, r := range settings.Require {
		lines = append(lines, fmt.Sprintf("  Reactivate guard.skills.require/%s: %s on %s requires %s", r.Name,
			strings.Join(r.On, ", "), check.Clean(strings.Join(r.Files, ", ")), strings.Join(r.Skills, ", ")))
	}
	return lines
}

func applyRuleSuggestions(plan *setup.Plan, root string, c *config.Config, base []byte, report rulesReport) error {
	if len(report.Suggestions) == 0 {
		fmt.Println("No new rule suggestions.")
		return nil
	}
	fmt.Println("PROJECT —", check.Clean(root))
	p := &prompts{input: bufio.NewScanner(os.Stdin)}
	selected, err := chooseRules(p, report.Suggestions, 0, "cancel")
	if err != nil {
		return err
	}
	if len(selected) == 0 {
		return errCancel
	}
	opts, lines, err := selectedRules(p, c, report.Suggestions, 0, selected)
	if err != nil {
		return err
	}
	data, err := config.Configure(base, opts)
	if err != nil {
		return err
	}
	next, err := config.Parse(c.Path, data)
	if err != nil {
		return err
	}
	if err := plan.Put(config.FileName, data); err != nil {
		return err
	}
	preview := []string{"Update argos.toml"}
	if !report.ConfigExists {
		preview[0] = "Create argos.toml (staged secret detection)"
	} else if c.Verify == nil && next.Verify != nil {
		preview = append(preview, "  Add [verify] (staged secret detection)")
	}
	return finishReview(plan, root, next, append(preview, lines...), false)
}
