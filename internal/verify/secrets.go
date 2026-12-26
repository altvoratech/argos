package verify

import (
	_ "embed"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/viper"
	gitleaks "github.com/zricethezav/gitleaks/v8/config"
	"github.com/zricethezav/gitleaks/v8/detect"

	"github.com/altvoratech/argos/internal/repo"
)

//go:embed secrets.toml
var secretRules string

var detector = sync.OnceValues(func() (*detect.Detector, error) {
	viper.SetConfigType("toml")
	if err := viper.ReadConfig(strings.NewReader(secretRules)); err != nil {
		return nil, err
	}
	var raw gitleaks.ViperConfig
	if err := viper.Unmarshal(&raw); err != nil {
		return nil, err
	}
	rules, err := raw.Translate()
	if err != nil {
		return nil, err
	}
	return detect.NewDetector(rules), nil
})

var (
	exampleFiles = []string{".env.example", ".env.sample", ".env.template"}
	secretFiles  = []string{
		".env", ".env.*", "*.env", ".envrc", ".netrc", ".pgpass", "id_rsa", "id_ed25519", "id_ecdsa",
		"*.pem", "*.key", "*.p8", "*.p12", "*.pfx", "*.jks", "credentials.json", "service-account*.json",
	}
)

// secrets looks at the names and at the added lines. A finding never holds the value.
func secrets(changes []repo.Change) ([]Finding, error) {
	d, err := detector()
	if err != nil {
		return nil, err
	}
	var found []Finding
	for _, c := range changes {
		add := func(f Finding) {
			if !excused(f.Rule, c.Message) {
				found = append(found, f)
			}
		}
		for _, file := range c.Present {
			if secretFile(path.Base(file)) {
				add(Finding{Rule: "secrets/file-name", File: file, Commit: c.Commit,
					Message: "this kind of file holds secrets. Remove it with: git rm --cached, and add it to .gitignore"})
			}
		}
		for _, block := range c.Added {
			for _, f := range d.Detect(detect.Fragment{Raw: block.Text, FilePath: block.File}) {
				add(Finding{Rule: "secrets/" + f.RuleID, File: block.File, Line: block.Line + f.StartLine, Commit: c.Commit,
					Message: "looks like a secret. If it is real, replace it even after removing it from here. If not, end the line with a comment: gitleaks:allow"})
			}
		}
	}
	return found, nil
}

func secretFile(name string) bool {
	name = strings.ToLower(name)
	return !slices.Contains(exampleFiles, name) && slices.ContainsFunc(secretFiles, func(pattern string) bool {
		ok, _ := path.Match(pattern, name)
		return ok
	})
}

// Redact replaces what looks like a secret, before a text goes to somebody else.
func Redact(text string) (string, int, error) {
	d, err := detector()
	if err != nil {
		return "", 0, err
	}
	count := 0
	for _, f := range d.DetectString(text) {
		if f.Secret != "" {
			text = strings.ReplaceAll(text, f.Secret, "[secret removed]")
			count++
		}
	}
	return text, count, nil
}
