package cli

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/docscan"
	"github.com/altvoratech/argos/internal/privatefile"
	"github.com/altvoratech/argos/internal/setup"
	"github.com/altvoratech/argos/internal/skills"
)

func TestExplicitAccountAndProject(t *testing.T) {
	t.Chdir(t.TempDir())
	home := isolatedHome(t)
	docsWrite(t, filepath.Join(home, "config/argos/argos.toml"), "version=1\n[verify]\n")
	if out := docsRun(t, "project"); !strings.Contains(out, "argos project setup") {
		t.Fatal("used the account configuration as a project:", out)
	}
	if out := docsRun(t, "user"); !strings.Contains(out, "argos user update") {
		t.Fatal(out)
	}
	for _, args := range [][]string{{"project", "validate"}, {"project", "init", "--user"}, {"project", "update", "--user=true"}, {"user", "uninstall", "-project"}, {"user", "setup", "--user=false"}, {"user", "verify"}, {"project", "verify", "--config=foreign"}, {"project", "restore", "../outside"}} {
		if _, err := output(t, args...); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	noSetupFile(t, config.FileName)
	guided(t, "y\n", "user", "connect", "omp")
	newRepo(t, "")
	isolated := filepath.Join(home, "config")
	t.Setenv("XDG_CONFIG_HOME", isolated)
	out := docsRun(t, "project", "update", "--hooks")
	if !strings.Contains(out, "user hook detected") {
		t.Fatal(out)
	}
	noSetupFile(t, ".omp/extensions/argos.ts")
	if out = docsRun(t, "project", "verify"); !strings.Contains(out, "secrets") {
		t.Fatal(out)
	}
	if out = docsRun(t, "project", "update", "--help"); !strings.Contains(out, "restore ID") {
		t.Fatal(out)
	}
}

func TestProjectReviewMigration(t *testing.T) {
	r := newRepo(t, `root=["argos.toml","legacy/","src/"]
[[verify.frozen]]
name="migrations"
files=["legacy/**"]
[[verify.forbid]]
name="future"
files=["later/**"]
pattern='example'
message='Use the replacement.'
[guard.skills]
enabled=true
[[guard.skills.require]]
name="db"
files=["*.ts"]
skills=["old","argos"]
`)
	isolatedHome(t)
	r.write("next/migration.sql", "-- example")
	r.write("src/main.ts", "export {}")
	const old = ".agents/skills/old/"
	docsWrite(t, old+"SKILL.md", "---\nname: old\ndescription: Old DB\n---\nSee [file](gone.md).")
	docsWrite(t, old+"rules/a.md", "[invalid](broken.md)")
	docsWrite(t, ".claude/skills/manual/rules/test.md", "[invalid](missing.md)")
	docsWrite(t, "README.md", "# Project")
	docsRun(t, "project", "skill", "update", "--scan")
	if out := docsRun(t, "project", "docs", "status"); !strings.Contains(out, "1 active") || !strings.Contains(out, "Broken active references: 0") {
		t.Fatal(out)
	}
	out := docsRun(t, "project")
	for _, want := range []string{"next/", "legacy/", "no current match", "context: current"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s: %s", want, out)
		}
	}
	before := setupFile(t, config.FileName)
	guide := setupFile(t, skills.GeneratedPath)
	guided(t, "q\n", "project", "update", "--souei")
	if !bytes.Equal(before, setupFile(t, config.FileName)) {
		t.Fatal("cancelled changes written")
	}
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(filepath.Join(root, config.FileName), before)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := docscan.Changes(t.Context(), root, "")
	if err != nil {
		t.Fatal(err)
	}
	list, err := skills.List(root)
	if err != nil {
		t.Fatal(err)
	}
	items, err := reviewItems(root, c, changes, list)
	if err != nil {
		t.Fatal(err)
	}
	selected := make(map[int]bool)
	for i, item := range items {
		selected[i] = item.id == "verify.frozen/migrations" || item.addRoot == "next/" || item.dropRoot == "legacy/" || item.skill.Name == "old"
	}
	p := &prompts{input: bufio.NewScanner(strings.NewReader("edit\nnext/**\n"))}
	edits, archive, err := selectChanges(p, c, items, selected)
	if err != nil {
		t.Fatal(err)
	}
	data, err := config.Review(before, edits)
	if err != nil {
		t.Fatal(err)
	}
	c, err = config.Parse(c.Path, data)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "legacy/") || strings.Join(c.Verify.Root, ",") != "argos.toml,src/,next/" ||
		len(c.Verify.Forbid) != 1 || len(c.Verify.Frozen) != 1 || c.Verify.Frozen[0].Files[0] != "next/**" ||
		strings.Join(c.Guard.Skills.Require[0].Skills, ",") != "argos" {
		t.Fatal(string(data))
	}
	plan := setup.New(root)
	if _, err = plan.Read(config.FileName); err != nil {
		t.Fatal(err)
	}
	if err = plan.Put(config.FileName, data); err != nil {
		t.Fatal(err)
	}
	if _, err = archiveSkills(root, plan, archive); err != nil {
		t.Fatal(err)
	}
	if err = planScan(plan, root, c, false); err != nil {
		t.Fatal(err)
	}
	store, file, err := reviewStorage(root, "migration")
	if err != nil {
		t.Fatal(err)
	}
	if err = plan.PlanReviewBackup(store, file); err != nil {
		t.Fatal(err)
	}
	if err = store.Apply(); err != nil {
		t.Fatal(err)
	}
	if err = plan.Apply(); err != nil {
		t.Fatal(err)
	}
	noSetupFile(t, old+"SKILL.md")
	noSetupFile(t, old+"rules/a.md")
	docsRun(t, "project", "skill", "check")
	if out := docsRun(t, "project"); !strings.Contains(out, "not fully staged") || !strings.Contains(out, "context: current") {
		t.Fatal(out)
	}
	restore := setup.New(root)
	store, file, err = reviewStorage(root, "migration")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = restore.PlanReviewRestore(store, file); err != nil {
		t.Fatal(err)
	}
	if err = restore.Apply(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, setupFile(t, config.FileName)) || !bytes.Equal(guide, setupFile(t, skills.GeneratedPath)) || string(setupFile(t, old+"rules/a.md")) != "[invalid](broken.md)" {
		t.Fatal("incomplete restoration")
	}
}

func TestProjectReviewRequiresHuman(t *testing.T) {
	project(t, "version=1\n[verify]\n[[verify.frozen]]\nname='future'\nfiles=['later/**']\n")
	home := isolatedHome(t)
	t.Setenv("AGENT", "test")
	before := setupFile(t, config.FileName)
	stdin(t, "1\nremove\napply\n")
	_, err := output(t, "project", "update")
	if err == nil || !strings.Contains(err.Error(), "only a person") || !bytes.Equal(before, setupFile(t, config.FileName)) {
		t.Fatalf("agent applied a policy change: %v", err)
	}
	noSetupFile(t, filepath.Join(home, "config/argos/backups"))
}

func TestUpdateBackupRestoresOnlyItsScope(t *testing.T) {
	home := isolatedHome(t)
	t.Chdir(home)
	const settings = ".claude/settings.json"
	const record = "config/argos/integrations.json"
	const backup = "config/argos/backups/user.argos-backup"
	guided(t, "y\n", "connect", "claude", "--user")
	old := legacySettings(t, settings, "global")
	metadata := setupFile(t, record)
	for _, args := range [][]string{{"update", "--user", "--rollback"}, {"update", "--user", "--rollback", "--backup"}} {
		stdin(t, "y\n")
		if _, err := output(t, args...); err == nil {
			t.Fatalf("accepted %v without a backup", args)
		}
	}
	guided(t, "\n", "update", "--user", "--backup")
	noSetupFile(t, backup)
	if !bytes.Equal(old, setupFile(t, settings)) {
		t.Fatal("declined backup changed Claude")
	}
	guided(t, "y\n", "update", "--user", "--backup")
	f, err := os.Open(backup)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := f.Stat(); err != nil || !privatefile.Private(f, info) {
		f.Close()
		t.Fatalf("backup not private: %v, %v", info, err)
	}
	f.Close()
	current := setupFile(t, settings)
	if bytes.Equal(old, current) || bytes.Equal(metadata, setupFile(t, record)) {
		t.Fatal("expected changed settings and ownership record")
	}
	guided(t, "", "update", "--backup", "--user")
	guided(t, "n\n", "update", "--user", "--rollback")
	if !bytes.Equal(current, setupFile(t, settings)) {
		t.Fatal("restored without confirmation")
	}
	newRepo(t, "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	stdin(t, "y\n")
	if _, err := output(t, "update", "--rollback"); err == nil || !strings.Contains(err.Error(), "no update backup") {
		t.Fatalf("project consulted the user backup: %v", err)
	}
	guided(t, "y\n", "update", "--rollback", "--user")
	if !bytes.Equal(old, setupFile(t, filepath.Join(home, settings))) || !bytes.Equal(metadata, setupFile(t, filepath.Join(home, record))) {
		t.Fatal("rollback did not restore both files byte for byte")
	}
	noSetupFile(t, settings)
}

func TestAgentRollbackRequiresConsentInBothScopes(t *testing.T) {
	for _, scope := range []string{"project", "user"} {
		t.Run(scope, func(t *testing.T) {
			newRepo(t, "")
			home := isolatedHome(t)
			root, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			paths := []string{".agents/hooks.json", ".opencode/plugins/argos.js"}
			rollback := []string{"project", "update", "--hooks", "--rollback"}
			plan := setup.New(root)
			if scope == "user" {
				root = home
				plan = setup.NewUser(root)
				paths = []string{".gemini/config/hooks.json", "config/opencode/plugins/argos.js"}
				rollback = []string{"user", "update", "--rollback"}
			}
			store, file, _, err := updateStorage(root, scope == "user")
			if err != nil {
				t.Fatal(err)
			}
			// Back up real installed files without depending on a specific
			// historical release of either integration.
			old := map[string][]byte{}
			agents := []string{"antigravity", "opencode"}
			// Antigravity cannot be installed on Windows.
			if runtime.GOOS == "windows" {
				agents, paths = agents[1:], paths[1:]
			}
			for i, agent := range agents {
				guided(t, "y\n", scope, "connect", agent)
				path := paths[i]
				data, err := plan.Read(path)
				if err != nil || data == nil {
					t.Fatalf("missing %s: %v", path, err)
				}
				old[path] = data
				if err := plan.Put(path, append(data, '\n')); err != nil {
					t.Fatal(err)
				}
			}
			if err := plan.PlanBackup(store, file); err != nil {
				t.Fatal(err)
			}
			if err := store.Apply(); err != nil {
				t.Fatal(err)
			}
			if err := plan.Apply(); err != nil {
				t.Fatal(err)
			}
			guided(t, "n\n", rollback...)
			for path, original := range old {
				if !bytes.Equal(setupFile(t, filepath.Join(root, path)), append(original, '\n')) {
					t.Fatalf("restored %s without approval", path)
				}
			}
			guided(t, "y\n", rollback...)
			for path, original := range old {
				if !bytes.Equal(setupFile(t, filepath.Join(root, path)), original) {
					t.Fatalf("rollback failed to restore %s", path)
				}
			}
		})
	}
}

func TestUpdateScanRespectsConsentAndRollback(t *testing.T) {
	project(t, "version=1\n[verify]\n")
	isolatedHome(t)
	docsWrite(t, "README.md", "before")
	docsRun(t, "skill", "update", "--scan")
	files := append(skills.ContextPaths(), skills.GeneratedPath)
	old := make(map[string][]byte)
	for _, path := range files {
		old[path] = setupFile(t, path)
	}
	docsWrite(t, "README.md", "after")
	docsWrite(t, "new.md", "new")
	for _, input := range []string{"\n", "2\nn\n", "3\nq\n"} {
		guided(t, input, "update")
		if !bytes.Equal(old[skills.GeneratedPath], setupFile(t, skills.GeneratedPath)) {
			t.Fatal("context refreshed without confirmation")
		}
	}
	guided(t, "local\ny\n", "update", "--backup")
	docsRun(t, "skill", "check")
	if bytes.Equal(old[skills.ReconcilePath], setupFile(t, skills.ReconcilePath)) {
		t.Fatal("reconciliation skill not refreshed")
	}
	guided(t, "2\ny\n", "update", "--backup") // no change must not replace backup
	guided(t, "y\n", "update", "--rollback")
	for _, path := range files {
		if !bytes.Equal(old[path], setupFile(t, path)) {
			t.Errorf("rollback left a mixed context at %s", path)
		}
	}
	if err := os.Remove(skills.ReconcilePath); err != nil {
		t.Fatal(err)
	}
	guided(t, "", "update")
	noSetupFile(t, skills.ReconcilePath)
}

func TestUpdateBackupFailureAndRollbackConflicts(t *testing.T) {
	newRepo(t, "")
	home := isolatedHome(t)
	guided(t, "", "connect", "claude")
	guided(t, "", "skill", "init")
	const settings = ".claude/settings.json"
	old := legacySettings(t, settings, "project")
	guide := setupFile(t, skills.GeneratedPath)
	doctorFile(t, "argos.toml", "version=1\n[verify]\nrequired=['updated.txt']\n", 0o600)
	blocked := filepath.Join(home, "config/argos/backups")
	doctorFile(t, blocked, "not a directory", 0o600)
	stdin(t, "y\n")
	if _, err := output(t, "update", "--backup"); err == nil || !bytes.Equal(old, setupFile(t, settings)) || !bytes.Equal(guide, setupFile(t, skills.GeneratedPath)) {
		t.Fatal("backup failure allowed a partial update")
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	guided(t, "y\n", "update", "--backup")
	current := setupFile(t, settings)
	fresh := setupFile(t, skills.GeneratedPath)
	doctorFile(t, skills.GeneratedPath, "edited later", 0o600)
	stdin(t, "y\n")
	if _, err := output(t, "update", "--rollback"); err == nil || !bytes.Equal(current, setupFile(t, settings)) || string(setupFile(t, skills.GeneratedPath)) != "edited later" {
		t.Fatal("rollback overwrote later edits or restored just one file")
	}
	if err := os.Remove(skills.GeneratedPath); err != nil {
		t.Fatal(err)
	}
	stdin(t, "y\n")
	if _, err := output(t, "update", "--rollback"); err == nil {
		t.Fatal("accepted rollback after removal")
	}
	noSetupFile(t, skills.GeneratedPath)
	doctorFile(t, skills.GeneratedPath, string(fresh), 0o600)
	guided(t, "y\n", "update", "--rollback")
	if !bytes.Equal(old, setupFile(t, settings)) || !bytes.Equal(guide, setupFile(t, skills.GeneratedPath)) {
		t.Fatal("project rollback failed")
	}
}
