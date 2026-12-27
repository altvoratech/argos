package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/docscan"
	"github.com/altvoratech/argos/internal/verify"
)

// Only suggest conventional document names, not every Markdown file in a tree.
var translatedReadme = regexp.MustCompile(`^readme[._-]([a-z]{2,3}(?:[-_][a-z]{2,4})?)\.md$`)

// Unlike the manifest-based skills wizard, a changelog rule needs evidence of
// actual source files. Never interpret a filename from the tree as a glob.
func docSourcePattern(file string) string {
	ext := path.Ext(file)
	switch ext {
	case ".go", ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".py", ".rs",
		".java", ".kt", ".kts", ".swift", ".rb", ".php", ".c", ".cpp", ".cs", ".dart", ".vue", ".svelte":
		return "*" + ext
	}
	return ""
}

func suggestDocRules(changes docscan.ChangeSet, current *config.Verify) (config.SetupOptions, error) {
	opts, skipped, err := suggestDocRulesQuiet(changes, current)
	for _, msg := range skipped {
		fmt.Println(msg)
	}
	return opts, err
}

func suggestDocRulesQuiet(changes docscan.ChangeSet, current *config.Verify) (config.SetupOptions, []string, error) {
	var opts config.SetupOptions
	var notes []string
	note := func(format string, args ...any) {
		notes = append(notes, fmt.Sprintf(format, args...))
	}
	untracked := make(map[string]bool, len(changes.Untracked))
	for _, file := range changes.Untracked {
		untracked[file] = true
	}
	if len(untracked) != 0 {
		note("Skipped %d untracked files. Stage intended files before running setup again.", len(untracked))
	}
	roots, sources := make(map[string]bool), make(map[string]bool)
	var readme, changelog string
	var translations []config.Together
	var skipped int
	for _, file := range changes.Paths {
		if untracked[file] || file == config.FileName {
			continue
		}
		if strings.ContainsAny(file, `*?[]{}!\`) || strings.IndexFunc(file, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
			skipped++
			continue
		}
		if changes.Git && current.Root == nil {
			name, _, dir := strings.Cut(file, "/")
			if dir {
				name += "/"
			}
			roots[name] = true
		}
		lower := strings.ToLower(file)
		switch lower {
		case "readme.md":
			readme = file
		case "changelog.md":
			changelog = file
		case "license", "license.md", "license.txt", "agents.md", "contributing.md", "security.md", "testing.md",
			"docs/index.md", "docs/usage.md", "docs/architecture.md", "docs/roadmap.md":
		default:
			match := translatedReadme.FindStringSubmatch(lower)
			if match == nil {
				if pattern := docSourcePattern(file); pattern != "" {
					sources[pattern] = true
				}
				continue
			}
			translations = append(translations, config.Together{Name: "readme-" + match[1], Require: []string{file}})
		}
		opts.Required = append(opts.Required, file)
	}
	// These are the only arbitrary path components shown in the wizard. A
	// token in a tracked filename must not be copied to the preview or config.
	for name := range roots {
		_, count, err := verify.Redact(name)
		if err != nil {
			return opts, notes, err
		}
		if count != 0 {
			delete(roots, name)
			skipped++
		}
	}
	if skipped != 0 {
		note("Skipped %d sensitive names or paths with special characters.", skipped)
	}
	switch {
	case current.Root != nil:
		note("Skipped verify.root: already configured.")
	case !changes.Git:
		note("Skipped verify.root: no Git index. Other suggestions use local files; verification requires Git.")
	case len(roots) == 0:
		note("Skipped verify.root: no eligible tracked project files.")
	default:
		roots[config.FileName] = true // The configuration itself needs to be allowed.
		opts.Root = slices.Sorted(maps.Keys(roots))
	}
	if current.Required != nil {
		note("Skipped verify.required: already configured.")
		opts.Required = nil
	} else if len(opts.Required) == 0 {
		note("Skipped verify.required: no canonical documents found.")
	}
	if current.Together != nil && len(current.Together) == 0 {
		note("Skipped verify.together: explicitly empty.")
		return opts, notes, nil
	}
	add := func(rule config.Together) {
		for _, existing := range current.Together {
			if existing.Name == rule.Name || existing.RequireSet.Any(rule.Require) {
				note("Skipped verify.together/%s: name or companion already covered.", rule.Name)
				return
			}
		}
		if slices.ContainsFunc(opts.Together, func(r config.Together) bool { return r.Name == rule.Name }) {
			note("Skipped duplicate language for verify.together/%s.", rule.Name)
			return
		}
		opts.Together = append(opts.Together, rule)
	}
	if readme != "" && len(translations) != 0 {
		for _, rule := range translations {
			rule.When = []string{readme}
			add(rule)
		}
	} else {
		note("Skipped README pairing: no primary and translated README pair.")
	}
	if changelog != "" && len(sources) != 0 {
		add(config.Together{Name: "changelog", When: slices.Sorted(maps.Keys(sources)), Require: []string{changelog}})
	} else {
		note("Skipped changelog pairing: need a changelog and recognized source files.")
	}
	return opts, notes, nil
}

func setupDocs(root string) error {
	s, err := newSetup(root, false)
	if err != nil {
		// A parse error may quote private project settings.
		return errors.New("cannot read or validate project argos.toml; no changes made")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	changes, err := docscan.Changes(ctx, root, "")
	if err != nil {
		return err
	}
	fmt.Println("Argos — Documentation rules. Enter skips a suggestion. Type q to cancel.")
	current := s.config.Verify
	if current == nil {
		current = &config.Verify{}
	}
	suggestions, err := suggestDocRules(changes, current)
	if err != nil {
		return err
	}
	p := &prompts{input: bufio.NewScanner(os.Stdin)}
	var preview []string
	accept := func(rule, question string) bool {
		if p.err != nil || !p.yes(rule+"\n"+question, false) {
			return false
		}
		preview = append(preview, rule)
		return true
	}
	opts := &s.opts
	if files := suggestions.Root; len(files) != 0 {
		question := "Restrict new root files to this list? Directories remain unrestricted."
		if slices.ContainsFunc(files, func(name string) bool { return strings.HasSuffix(name, "/") }) {
			question = "Restrict new root files and directories to this list?"
		}
		if accept(fmt.Sprintf("verify.root: %q", files), question) {
			opts.Root = files
		}
	}
	if files := suggestions.Required; len(files) != 0 && accept(fmt.Sprintf("verify.required: %q", files), "Require these documents to stay in Git?") {
		opts.Required = files
	}
	for _, r := range suggestions.Together {
		rule := fmt.Sprintf("verify.together/%s: when %q require %q", r.Name, r.When, r.Require)
		if accept(rule, "Require this companion change? Names without a slash match in every directory.") {
			opts.Together = append(opts.Together, r)
		}
	}
	if p.err != nil {
		return endPrompt(p.err)
	}
	s.docPreview = preview
	if p.yes("Generate or refresh argos and argos-reconcile and configure optional documentation checks?", false) {
		s.configureContext(p, nil)
	}
	if p.err != nil {
		return endPrompt(p.err)
	}
	if !s.scan && len(preview) == 0 {
		fmt.Println("No changes needed.")
		return nil
	}
	return s.apply(p)
}
