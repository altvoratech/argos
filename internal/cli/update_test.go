package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/altvoratech/argos/internal/skills"
)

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
	if info, err := os.Stat(backup); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("backup not private: %v, %v", info, err)
	}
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
