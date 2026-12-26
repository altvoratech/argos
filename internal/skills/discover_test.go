package skills

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkillDiscoveryPrefersLocalDocuments(t *testing.T) {
	root := t.TempDir()
	put := func(folder, name, body string) {
		t.Helper()
		dir := filepath.Join(root, folder, "skills", name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		doc := "---\nname: " + name + "\ndescription: |\n  Use before editing.\n---\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put(".claude", "db", "Claude instructions")
	put(".agents", "db", "Shared instructions")
	put(".claude", "auth", "Follow local rules")
	if err := os.Symlink("../../.claude/skills/auth", filepath.Join(root, ".agents/skills/auth")); err != nil {
		t.Fatal(err)
	}
	all, err := List(root)
	if err != nil || len(all) != 2 || all[0].Name != "auth" || all[1].Path != ".agents/skills/db/SKILL.md" {
		t.Fatalf("skills: %+v, %v", all, err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, ".agents/skills/outside")); err != nil {
		t.Fatal(err)
	}
	if _, err := Find(root, "outside"); err == nil {
		t.Fatal("followed a skill directory outside the project")
	}
	for _, doc := range []string{"just Markdown", "---\nname: other\ndescription: test\n---\nuse me", "---\nname: db\n---\nuse me", strings.Repeat("x", maxDocumentSize+1)} {
		if err := os.WriteFile(filepath.Join(root, ".agents/skills/db/SKILL.md"), []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Find(root, "db"); err == nil {
			t.Fatal("bad primary skill silently replaced by agent-specific copy")
		}
	}
}
