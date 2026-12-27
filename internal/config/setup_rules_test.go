package config

import (
	"slices"
	"strings"
	"testing"
)

func TestConfigureExtendedRulesPreservesCommentsAndCRLF(t *testing.T) {
	const before = "version = 1\r\n[verify] # keep\r\nlinks = false\r\n"
	on := true
	opts := SetupOptions{
		Links:         &on,
		SameKeys:      []SameKeys{{Name: "messages", Files: []string{"messages/*.json"}}},
		Commands:      []Command{{Name: "go-test", Run: "go test ./...", On: []string{"push"}, Files: []string{"*.go"}}},
		SkillRequires: []RequireSkill{{Name: "argos", Files: []string{"*.go"}, Skills: []string{"argos"}, On: []string{"write"}}},
	}
	got, err := Configure([]byte(before), opts)
	if err != nil {
		t.Fatal(err)
	}
	text := string(got)
	if strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n") || !strings.Contains(text, "[verify] # keep") {
		t.Fatalf("lost comments or CRLF line endings: %q", text)
	}
	c, err := Parse(FileName, got)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Verify.Links || len(c.Verify.SameKeys) != 1 || c.Verify.SameKeys[0].Name != "messages" ||
		len(c.Verify.Command) != 1 || !slices.Equal(c.Verify.Command[0].On, []string{"push"}) ||
		c.Guard == nil || c.Guard.Skills == nil || len(c.Guard.Skills.Require) != 1 || c.Guard.Skills.Require[0].Name != "argos" {
		t.Fatalf("unexpected parsed rules: %+v", c)
	}
}

func TestSameKeysRootPatterns(t *testing.T) {
	const rule = `version = 1
[[verify.same_keys]]
name = "messages"
files = `
	c, err := Parse(FileName, []byte(rule+`["./en.json", "./pt-BR.json", "fr.json", "locales/*.json"]`))
	if err != nil {
		t.Fatal(err)
	}
	files := c.Verify.SameKeys[0].FileSet
	for _, file := range []string{"en.json", "pt-BR.json", "fr.json", "app/fr.json", "locales/es.json"} {
		if !files.Match(file) {
			t.Errorf("missed %q", file)
		}
	}
	for _, file := range []string{"app/en.json", "app/i18n/pt-BR.json", "package.json", "app/locales/es.json"} {
		if files.Match(file) {
			t.Errorf("unexpected match for %q", file)
		}
	}
	for _, pattern := range []string{"../en.json", "./../en.json", "locales/../en.json", ".//en.json", "./"} {
		if _, err := Parse(FileName, []byte(rule+`["`+pattern+`"]`)); err == nil {
			t.Errorf("accepted %q", pattern)
		}
	}
}

func TestConfigureExtendedRulesRejectsConflicts(t *testing.T) {
	on := true
	for _, tc := range []struct {
		input string
		opts  SetupOptions
		want  string
	}{
		{"version=1\n[verify]\nLinks=false\n", SetupOptions{Links: &on}, "standard lower-case tables"},
		{"version=1\nverify={links=false}\n", SetupOptions{Links: &on}, "standard lower-case tables"},
		{"version=1\n[verify]\nsame_keys=[]\n", SetupOptions{SameKeys: []SameKeys{{Name: "m", Files: []string{"*.json"}}}}, "standard lower-case tables"},
		{"version=1\n[verify]\ncommand=[]\n", SetupOptions{Commands: []Command{{Name: "t", Run: "true"}}}, "standard lower-case tables"},
		{"version=1\n[[verify.command]]\nname='t'\nrun='true'\n", SetupOptions{Commands: []Command{{Name: "t", Run: "true"}}}, "repeated name"},
		{"version=1\n[guard.skills]\nrequire=[]\n", SetupOptions{SkillRequires: []RequireSkill{{Name: "argos", Files: []string{"*.go"}, Skills: []string{"argos"}}}}, "standard lower-case tables"},
		{"version=1\nverify.links=false\n", SetupOptions{Root: []string{"README.md"}}, "standard lower-case tables"},
		{"version=1\nverify.links=false\n", SetupOptions{Required: []string{"README.md"}}, "standard lower-case tables"},
		{"version=1\nverify.links=false\n", SetupOptions{Structure: &on}, "standard lower-case tables"},
		{"version=1\nverify.structure=false\n", SetupOptions{Links: &on}, "standard lower-case tables"},
		{"version=1\nverify.links=false\n", SetupOptions{Links: &on, Root: []string{"README.md"}}, "standard lower-case tables"},
		{"version=1\nverify.same_keys=[]\n", SetupOptions{SameKeys: []SameKeys{{Name: "m", Files: []string{"*.json"}}}}, "standard lower-case tables"},
		{"version=1\nverify.command=[]\n", SetupOptions{Commands: []Command{{Name: "t", Run: "true"}}}, "standard lower-case tables"},
		{"version=1\nVERIFY.links=false\n", SetupOptions{Root: []string{"README.md"}}, "standard lower-case tables"},
		{"version=1\nVERIFY.links=false\n", SetupOptions{Links: &on}, "standard lower-case tables"},
		{"version=1\n\"verify\".links=false\n", SetupOptions{Root: []string{"README.md"}}, "standard lower-case tables"},
		{"version=1\n'verify'.links=false\n", SetupOptions{Required: []string{"README.md"}}, "standard lower-case tables"},
		{"version=1\nverify.links=false\n", SetupOptions{Links: &on, Structure: &on}, "standard lower-case tables"},
		{"version=1\nguard.skills.enabled=true\n", SetupOptions{OnMissing: "ask"}, "standard lower-case tables"},
		{"version=1\n'guard'.'skills'.enabled=true\n", SetupOptions{CheckContext: &on}, "standard lower-case tables"},
		{"version=1\n[guard]\nskills.enabled=true\n", SetupOptions{CheckContext: &on}, "standard lower-case tables"},
	} {
		if out, err := Configure([]byte(tc.input), tc.opts); err == nil || out != nil {
			t.Errorf("accepted conflicting edit of %q: %s", tc.input, out)
		} else if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Configure(%q) error = %q, want substring %q", tc.input, err.Error(), tc.want)
		}
	}

	// Dotted verify.links allows in-place Links update and TOML-valid sub-table arrays,
	// and [[verify.command]] alone allows appending [verify].
	for _, tc := range []struct {
		name, input string
		opts        SetupOptions
	}{
		{"links", "version=1\nverify.links=false\n", SetupOptions{Links: &on}},
		{"quoted_links", "version=1\n'verify'.links=false\n", SetupOptions{Links: &on}},
		{"together", "version=1\nverify.links=false\n", SetupOptions{Together: []Together{{Name: "c", When: []string{"*.go"}, Require: []string{"CHANGELOG.md"}}}}},
		{"same_keys", "version=1\nverify.links=false\n", SetupOptions{SameKeys: []SameKeys{{Name: "m", Files: []string{"*.json"}}}}},
		{"command", "version=1\nverify.links=false\n", SetupOptions{Commands: []Command{{Name: "t", Run: "true"}}}},
		{"command_then_verify", "version=1\n[[verify.command]]\nname='t'\nrun='true'\n", SetupOptions{Links: &on}},
	} {
		t.Run("dotted_"+tc.name, func(t *testing.T) {
			got, err := Configure([]byte(tc.input), tc.opts)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if _, err := Parse(FileName, got); err != nil {
				t.Fatalf("invalid output TOML %q: %v", got, err)
			}
		})
	}
}

func TestHasSettingDetectsCaseAliasesAndInlineTables(t *testing.T) {
	for _, tc := range []struct {
		input, section, key string
		want                bool
	}{
		{"version=1\n[verify]\nlinks=false\n", "verify", "links", true},
		{"version=1\n[VERIFY]\nLinks=false\n", "verify", "links", true},
		{"version=1\nverify={structure=false}\n", "verify", "structure", true},
		{"version=1\nverify.links=false\n", "verify", "links", true},
		{"version=1\nguard={skills={require=[]}}\n", "guard.skills", "require", true},
		{"version=1\nguard={skills.enabled=false}\n", "guard.skills", "enabled", true},
		{"version=1\n[verify]\nrequired=[]\n", "verify", "links", false},
		{"version=1\n# [verify]\n# links = false\n", "verify", "links", false},
		{"verify = ", "verify", "links", false},
	} {
		if got := HasSetting([]byte(tc.input), tc.section, tc.key); got != tc.want {
			t.Errorf("HasSetting(%q, %q, %q) = %v, want %v", tc.input, tc.section, tc.key, got, tc.want)
		}
	}
}
