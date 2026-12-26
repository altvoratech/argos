package config

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func TestConfigurePreservesHandEdits(t *testing.T) {
	const source = `version = 1
name = '''Example:
[verify]
structure = false
[[guard.skills.require]]
'''
# [guard.skills]
# enabled = false
[ "verify" ] # keep
  'structure'=false  # turn on
links = true
[guard . 'skills']
enabled = false
on_missing='ask' # policy
max_uses = 2

[[guard.skills.require]]
name = 'other'
skills = ['database']
files = ['sql/**']
on = ['read']

[[guard.skills.require]] # my note
files = [
  'old/**', # keep the comment
]
message = 'Read the project guide'
skills = ['argos']
name = 'argos'
`
	before := strings.ReplaceAll(source, "\n", "\r\n")
	want := strings.NewReplacer(
		"'structure'=false", "'structure'=true",
		"\r\nenabled = false", "\r\nenabled = true",
		"on_missing='ask'", "on_missing='deny'",
		"'old/**'", `'src/**', "docs/\"notes\".md"`,
	).Replace(before)
	on := true
	opts := SetupOptions{Structure: &on, Enabled: &on, OnMissing: "deny", Files: []string{"src/**", `docs/"notes".md`}}
	data := []byte(before)
	got, err := Configure(data, opts)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want || string(data) != before {
		t.Fatalf("changed text outside the previewed settings:\n%s", got)
	}
	again, err := Configure(got, opts)
	if err != nil || !bytes.Equal(again, got) {
		t.Fatalf("second setup changed the file: %v\n%s", err, again)
	}
}

func TestConfigureAddsSectionsAroundExamples(t *testing.T) {
	const examples = "version = 1\r\n# [verify]\r\n# structure = false\r\n# [[guard.skills.require]]\r\n# name = 'argos'\r\n"
	on := true
	opts := SetupOptions{Structure: &on, Enabled: &on, OnMissing: "ask", Files: []string{"*.go"}}
	for _, tail := range []string{"", "[guard.skills] # last", "[verify]\r\n# structure = true\r\n"} {
		data, err := Configure([]byte(examples+tail), opts)
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if !strings.HasPrefix(text, examples) || strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n") ||
			strings.HasSuffix(text, "\n") != strings.HasSuffix(examples+tail, "\n") {
			t.Fatalf("lost examples or changed line endings: %q", text)
		}
		c, err := Parse("project/argos.toml", data)
		if err != nil {
			t.Fatal(err)
		}
		if c.Verify == nil || !c.Verify.Structure || c.Guard == nil || c.Guard.Skills == nil || !c.Guard.Skills.Enabled || len(c.Guard.Skills.Require) != 1 {
			t.Fatalf("settings inserted in the wrong table:\n%s", text)
		}
		r := c.Guard.Skills.Require[0]
		if r.Name != "argos" || !slices.Equal(r.Files, opts.Files) || !slices.Equal(r.Skills, []string{"argos"}) || !slices.Equal(r.On, []string{"write"}) {
			t.Fatalf("wrong rule: %+v", r)
		}
		again, err := Configure(data, opts)
		if err != nil || !bytes.Equal(data, again) {
			t.Fatalf("second setup changed the file: %v\n%s", err, again)
		}
	}
}

func TestConfigureRemovesPatternsNotComments(t *testing.T) {
	const before = `version=1
[[guard.skills.require]]
name='argos'
files=[
  "first" # a comma, in a note
  , "second", # second note
  "third",
] # trailing
skills=['argos']
on=['write']`
	got, err := Configure([]byte(before), SetupOptions{Files: []string{"src/**"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, note := range []string{"# a comma, in a note", "# second note", "# trailing"} {
		if !strings.Contains(string(got), note) {
			t.Fatalf("lost %s:\n%s", note, got)
		}
	}
	c, err := Parse(FileName, got)
	if err != nil {
		t.Fatal(err)
	}
	if files := c.Guard.Skills.Require[0].Files; !slices.Equal(files, []string{"src/**"}) {
		t.Fatalf("files = %q", files)
	}
}

func TestConfigureLeavesCustomRulesAlone(t *testing.T) {
	const base = "version=1\n[guard.skills]\nenabled=true\n[[guard.skills.require]]\nname='argos'\nfiles=['mine']\n"
	off := false
	for _, custom := range []string{"skills=['argos','sql']", "skills=['other']", "skills=['argos']\non=['read','write']"} {
		input := []byte(base + custom)
		if data, err := Configure(input, SetupOptions{Files: []string{"mine"}}); err == nil || data != nil {
			t.Errorf("accepted an edit of a custom rule: %s", custom)
		}
		got, err := Configure(input, SetupOptions{Enabled: &off})
		if err != nil || string(got) != strings.Replace(base, "enabled=true", "enabled=false", 1)+custom {
			t.Errorf("toggling verification touched a custom rule: %v\n%s", err, got)
		}
	}
}

func TestConfigureRejectsInvalidOrUnsupportedEdits(t *testing.T) {
	on := true
	for _, tc := range []struct {
		data string
		opts SetupOptions
	}{
		{"version=1\n[verify]\nstrcture=true", SetupOptions{}},
		{"version=1\n[guard.skills]\nenabled=true", SetupOptions{}},
		{"version=1\n[verify]", SetupOptions{Enabled: &on}},
		{"version=1\n[verify]", SetupOptions{OnMissing: "allow"}},
		{"version=1\n[verify]", SetupOptions{Files: []string{"/etc/**"}}},
		{"version=1\n[[guard.skills.require]]\nname='argos'\nfiles=['a']\nskills=['argos']", SetupOptions{Files: []string{}}},
		{"version=1\nverify={structure=false}", SetupOptions{Structure: &on}},
		{"version=1\n[verify]\nStructure=false", SetupOptions{Structure: &on}},
	} {
		if got, err := Configure([]byte(tc.data), tc.opts); err == nil || got != nil {
			t.Errorf("unsafe preview for %q: %s", tc.data, got)
		}
	}
}
