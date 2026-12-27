package cli

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/altvoratech/argos/internal/config"
)

func TestSetupDocsSelectivePreview(t *testing.T) {
	r := newRepo(t, `links=true # keep me
[[verify.command]]
name='local'
run='private-command'
[[verify.together]]
name='manual'
when=['deploy/**']
require=['manual.md']`)
	r.write("README.md", "private-content")
	r.write("README.es.md", "")
	r.write("CHANGELOG.md", "")
	r.write("src/app.ts", "")
	r.write("docs/architecture.md", "")
	r.write("docs/archive/obsolete.md", "")
	r.write("[wild]/x.rb", "")
	r.write(".env", "")
	r.write(token, "")
	doctorFile(t, "drafts/local.go", "", 0o600)
	before := setupFile(t, config.FileName)
	const answers = "y\nn\ny\ny\nn\n"
	for _, end := range []string{"", "q\n", "n\n", "\n"} {
		stdin(t, answers+end)
		out, err := output(t, "setup", "docs")
		if (err != nil) != (end == "") || !bytes.Equal(before, setupFile(t, config.FileName)) {
			t.Fatalf("changed without explicit confirmation: %v: %s", err, out)
		}
		_, preview, ok := strings.Cut(out, "Proposed changes:")
		if !ok || !strings.Contains(preview, "src/") || !strings.Contains(preview, "README.es.md") || !strings.Contains(preview, "*.ts") || strings.Contains(preview, "verify.required") {
			t.Fatalf("wrong selection in preview: %s", out)
		}
		for _, private := range []string{token, ".env", "private-", "drafts", "*.go", "[wild]", "*.rb"} {
			if strings.Contains(out, private) {
				t.Fatal("disclosed private data or proposed unsafe paths")
			}
		}
	}
	guided(t, answers+"y\n", "setup", "docs")
	c, err := config.Load(config.FileName)
	if err != nil {
		t.Fatal(err)
	}
	v := c.Verify
	if !slices.Equal(v.Root, []string{"CHANGELOG.md", "README.es.md", "README.md", "argos.toml", "docs/", "src/"}) || v.Required != nil || len(v.Together) != 3 || v.Together[0].Name != "manual" || !v.Together[1].WhenSet.Match("README.md") || !v.Together[2].RequireSet.Match("CHANGELOG.md") {
		t.Fatalf("wrong selected rules: %+v", v)
	}
	guided(t, "y\nn\ny\n", "setup", "docs")
	c, err = config.Load(config.FileName)
	if err != nil || !slices.Equal(c.Verify.Required, []string{"CHANGELOG.md", "README.es.md", "README.md", "docs/architecture.md"}) {
		t.Fatalf("wrong required documents: %v", err)
	}
	before = setupFile(t, config.FileName)
	out := guided(t, "n\n", "setup", "docs")
	if !strings.Contains(out, "already configured") || strings.Contains(out, "Proposed changes") || !bytes.Equal(before, setupFile(t, config.FileName)) {
		t.Fatalf("repeated setup changed existing choices: %s", out)
	}
}

func TestSetupDocsWithoutGitKeepsEmptyLists(t *testing.T) {
	project(t, "version=1\n[verify]\nrequired=[]\n")
	for _, file := range []string{"README.md", "README.fr.md", "README-fr.md", "personal/notes.md"} {
		doctorFile(t, file, "", 0o600)
	}
	out := guided(t, "y\nn\ny\n", "setup", "docs")
	if !strings.Contains(out, "no Git index") || !strings.Contains(out, "duplicate language") || strings.Contains(out, "personal") {
		t.Fatalf("wrong suggestions outside Git: %s", out)
	}
	c, err := config.Load(config.FileName)
	if err != nil || len(c.Verify.Together) != 1 || c.Verify.Root != nil || len(c.Verify.Required) != 0 {
		t.Fatalf("unexpected policy outside Git: %v", err)
	}
}

func TestSetupDocsUnbornAndMissingConfig(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	r := gitRepo{t}
	r.git("init", "-q", "-b", "main")
	doctorFile(t, "README.md", "", 0o600)
	doctorFile(t, "CHANGELOG.md", "", 0o600)
	doctorFile(t, "go.mod", "module sample", 0o600)
	if out := guided(t, "n\n", "setup", "docs"); !strings.Contains(out, "untracked") {
		t.Fatalf("did not explain skipped files: %s", out)
	}
	noSetupFile(t, config.FileName)
	r.git("add", ".")
	out := guided(t, "\ny\nn\nn\n", "setup", "docs")
	if !strings.Contains(out, "Create argos.toml") || strings.Contains(out, "*.go") {
		t.Fatalf("missing creation preview or invented source: %s", out)
	}
	noSetupFile(t, config.FileName)
	guided(t, "n\ny\nn\ny\n", "setup", "docs")
	c, err := config.Load(config.FileName)
	if err != nil || c.Verify.Root != nil || !slices.Equal(c.Verify.Required, []string{"CHANGELOG.md", "README.md"}) || len(c.Verify.Together) != 0 || !c.Verify.SecretsEnabled() {
		t.Fatalf("unexpected template changes: %v", err)
	}
}
