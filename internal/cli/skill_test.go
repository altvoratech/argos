package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/skills"
)

func TestSkillInProjectWithoutGit(t *testing.T) {
	project(t, "version=1\n[verify]\n")
	t.Setenv("PATH", t.TempDir())
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("src", 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir("src")
	run := func(args ...string) string {
		t.Helper()
		out, err := output(t, append([]string{"skill"}, args...)...)
		if err != nil {
			t.Fatalf("skill %v: %v", args, err)
		}
		return out
	}
	notCurrent := func() {
		t.Helper()
		if _, err := output(t, "skill", "check"); !errors.Is(err, Status(check.Warning)) {
			t.Fatalf("wanted stale or missing warning, got %v", err)
		}
	}
	preview := run("preview")
	notCurrent()
	if _, err := os.Stat(filepath.Join(root, ".agents")); !os.IsNotExist(err) {
		t.Fatal("preview or check created the skills directory")
	}
	run("init")
	run("check")
	path := filepath.Join(root, skills.GeneratedPath)
	if doc, err := os.ReadFile(path); err != nil || string(doc) != preview || strings.Contains(preview, "Souei") {
		t.Fatalf("unexpected generated skill: %s, %v", doc, err)
	}
	var list []struct{ Name, Path string }
	if err := json.Unmarshal([]byte(run("list", "--json")), &list); err != nil || len(list) != 1 || list[0].Name != "argos" || list[0].Path != skills.GeneratedPath {
		t.Fatalf("generated skill not discoverable: %+v, %v", list, err)
	}
	if err := os.WriteFile(filepath.Join(root, config.FileName), []byte("version=1\n[verify]\nstructure=true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	notCurrent()
	if _, err := output(t, "skill", "init"); err == nil {
		t.Fatal("init silently replaced stale skill")
	}
	run("update")
	run("check")
	if doc, err := os.ReadFile(path); err != nil || !bytes.Contains(doc, []byte("argos impact")) {
		t.Fatalf("missing Souei guidance: %s, %v", doc, err)
	}
}

func TestUpdatePreservesMissingAndEditedGuides(t *testing.T) {
	project(t, "version=1\n[verify]\n")
	guided(t, "", "update")
	if _, err := os.Stat(".agents"); !os.IsNotExist(err) {
		t.Fatal("update opted the project into guide generation")
	}
	if _, err := output(t, "skill", "init"); err != nil {
		t.Fatal(err)
	}
	const updated = "version=1\n[verify]\nrequired=['project.txt']\n"
	if err := os.WriteFile(config.FileName, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := output(t, "update", "project.txt"); err == nil {
		t.Fatal("update accepted a target other than its own document")
	}
	preview, err := output(t, "skill", "preview")
	if err != nil || !strings.Contains(preview, "project.txt") {
		t.Fatalf("preview: %q, %v", preview, err)
	}
	before := setupFile(t, skills.GeneratedPath)
	guided(t, "\n", "update")
	if !bytes.Equal(before, setupFile(t, skills.GeneratedPath)) {
		t.Fatal("updated the guide without confirmation")
	}
	guided(t, "y\n", "update")
	if got, err := os.ReadFile(skills.GeneratedPath); err != nil || string(got) != preview {
		t.Fatalf("guide differs from preview: %s, %v", got, err)
	}
	if got, err := os.ReadFile(config.FileName); err != nil || string(got) != updated {
		t.Fatalf("update changed project configuration: %s, %v", got, err)
	}
	if err := os.WriteFile(skills.GeneratedPath, []byte("personal instructions"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := output(t, "update"); err == nil {
		t.Fatal("update accepted a manual file")
	}
	if got, err := os.ReadFile(skills.GeneratedPath); err != nil || string(got) != "personal instructions" {
		t.Fatalf("update changed a manual document: %s, %v", got, err)
	}
}

func TestHelpDoesNotRunCommands(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{
		{"help", "init"}, {"init", "help"}, {"help", "update"}, {"update", "--help"}, {"help", "guard"},
		{"help", "skill", "update"}, {"skill", "update", "-h"}, {"skill", "help", "update"},
	} {
		out, err := output(t, args...)
		if err != nil || !strings.Contains(out, "Usage: argos ") {
			t.Fatalf("%v: %q, %v", args, out, err)
		}
		if strings.Contains(strings.Join(args, " "), "skill") && !strings.Contains(out, "Usage: argos skill update") {
			t.Fatalf("%v ignored the requested action: %q", args, out)
		}
	}
	if _, err := output(t, "help", "skill", "unknown"); err == nil {
		t.Fatal("help silently discarded the unknown action")
	}
	if files, err := os.ReadDir("."); err != nil || len(files) != 0 {
		t.Fatalf("help touched the project: %v %v", files, err)
	}
}

func TestInitSkillConflict(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, err := output(t, "init", "--user", "--skill"); err == nil {
		t.Fatal("created a skill for the user configuration")
	}
	if err := os.MkdirAll(filepath.Dir(skills.GeneratedPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skills.GeneratedPath, []byte("handwritten"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := output(t, "init", "--skill", "--souei"); err == nil {
		t.Fatal("init accepted a skill conflict")
	}
	if doc, err := os.ReadFile(skills.GeneratedPath); err != nil || string(doc) != "handwritten" {
		t.Fatalf("lost manual skill: %s, %v", doc, err)
	}
	if _, err := os.Stat(config.FileName); !os.IsNotExist(err) {
		t.Fatal("conflict left a partial project")
	}
	if err := os.Remove(skills.GeneratedPath); err != nil {
		t.Fatal(err)
	}
	if _, err := output(t, "init", "--skill", "--souei"); err != nil {
		t.Fatal(err)
	}
	if doc, err := os.ReadFile(skills.GeneratedPath); err != nil || !bytes.Contains(doc, []byte("Souei")) {
		t.Fatalf("combined init ignored structure checks: %s, %v", doc, err)
	}
}

func TestSkillDoesNotUseUserConfiguration(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, err := output(t, "init", "--user"); err != nil {
		t.Fatal(err)
	}
	if _, err := output(t, "skill", "init"); err == nil {
		t.Fatal("installed a skill from a machine configuration")
	}
	if err := os.MkdirAll(".claude/skills/editor", 0o700); err != nil {
		t.Fatal(err)
	}
	file := ".claude/skills/editor/SKILL.md"
	if err := os.WriteFile(file, []byte("---\nname: editor\ndescription: Editing\n---\nRead before editing.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := output(t, "skill", "list"); err != nil || !strings.Contains(out, file) {
		t.Fatalf("missing standalone skill: %s, %v", out, err)
	}
}
