package config

import (
	"slices"
	"strings"
	"testing"
)

func TestConfigureDocsPreservesRulesAndLineEndings(t *testing.T) {
	const before = `version=1
# [verify]
# root = ['*']
[ 'verify' ] # keep this
links=true
[[verify.together]]
name='other'
when=['frontend/**'] # unrelated
require=['manual.md']`
	input := strings.ReplaceAll(before, "\n", "\r\n")
	opts := SetupOptions{
		Root:     []string{"README.md", `my "files"/`},
		Required: []string{"README.md"},
		Together: []Together{{Name: "readme", When: []string{"README.md"}, Require: []string{"README.es.md"}}},
	}
	data, err := Configure([]byte(input), opts)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	want := strings.Replace(input, "links=true", "root = [\"README.md\", \"my \\\"files\\\"/\"]\r\nrequired = [\"README.md\"]\r\nlinks=true", 1)
	if !strings.HasPrefix(text, want+"\r\n\r\n[[verify.together]]\r\n") || strings.HasSuffix(text, "\n") || strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n") {
		t.Fatalf("changed unrelated rules or line endings: %q", text)
	}
	c, err := Parse(FileName, data)
	if err != nil {
		t.Fatal(err)
	}
	v := c.Verify
	if !slices.Equal(v.Root, opts.Root) || !slices.Equal(v.Required, opts.Required) || len(v.Together) != 2 || !v.Together[1].RequireSet.Match("README.es.md") {
		t.Fatalf("wrong rule scope: %+v", v)
	}
}

func TestConfigureDocsRejectsConflictingEdits(t *testing.T) {
	rules := []Together{{Name: "readme", When: []string{"README.md"}, Require: []string{"README.fr.md"}}}
	for _, tc := range []struct {
		input string
		opts  SetupOptions
	}{
		{"[verify]\nroot=[]", SetupOptions{Root: []string{"README.md"}}},
		{"[verify]\nRequired=['manual.md']", SetupOptions{Required: []string{"README.md"}}},
		{"verify={links=true}", SetupOptions{Root: []string{"src/"}}},
		{"[verify]\ntogether=[]", SetupOptions{Together: rules}},
		{"[[verify.together]]\nname='readme'\nwhen=['a']\nrequire=['b']", SetupOptions{Together: rules}},
	} {
		if data, err := Configure([]byte("version=1\n"+tc.input), tc.opts); err == nil || data != nil {
			t.Errorf("accepted conflicting edit of %q", tc.input)
		}
	}
}

func TestReviewRemovesOnlySelectedTable(t *testing.T) {
	const before = `version=1
[verify]
links=true
[[verify.frozen]]
files=['old/**']
name='keep'
  [[ 'verify' . 'command' ]] # operator note
run="""echo '# not a comment'
[[verify.frozen]]
"""
files=[
  'old', # retain
  # this too
]
name='old'
# settings below
[guard]
allow_scripts=true
[[guard.create]]
name='old'
files=['generated/**']`
	input := strings.ReplaceAll(before, "\n", "\r\n")
	out, err := Review([]byte(input), []RuleEdit{{ID: "verify.command/old", Remove: true}})
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	if !strings.HasPrefix(got, input[:strings.Index(input, "  [[")]) ||
		!strings.HasSuffix(got, input[strings.Index(input, "# settings below"):]) ||
		strings.Contains(got, "not a comment") || strings.Contains(got, "verify' . 'command") ||
		strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Fatalf("changed unrelated TOML or retained part of the command: %q", got)
	}
	for _, comment := range []string{"# operator note", "# retain", "# this too"} {
		if !strings.Contains(got, comment) {
			t.Errorf("lost %q: %q", comment, got)
		}
	}
}

func TestReviewEditsScopesWithoutChangingCompanions(t *testing.T) {
	const before = `version=1
[verify]
root=[] # previously empty
required=['old.md']
[[verify.together]]
when=[
  'old/**', # keep this note, including the comma
  'deleted/**',
]
require=['unchanged.md']
name='docs'
[[verify.reach]]
name='api'
from=['old/**']
to=['private/**']
[guard.skills]
enabled=true
check_context=true
[[guard.skills.require]]
skills=['argos','other']
name='docs'
files=['*.md']`
	out, err := Review([]byte(before), []RuleEdit{
		{ID: "guard.skills.require/docs", Values: []string{"other"}},
		{ID: "guard.skills.check_context", Values: []string{"false"}},
		{ID: "verify.reach/api", Values: []string{"api/**"}},
		{ID: "verify.together/docs", Values: []string{"docs/**"}},
		{ID: "verify.root", Values: []string{"docs/"}},
		{ID: "verify.required", Values: []string{"docs/index.md", "docs/user's guide.md"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, kept := range []string{"# previously empty", "# keep this note, including the comma", "require=['unchanged.md']", "to=['private/**']", "files=['*.md']"} {
		if !strings.Contains(string(out), kept) {
			t.Errorf("lost %q in %s", kept, out)
		}
	}
	c, err := Parse(FileName, out)
	if err != nil {
		t.Fatal(err)
	}
	v, s := c.Verify, c.Guard.Skills
	if !slices.Equal(v.Root, []string{"docs/"}) || !slices.Equal(v.Required, []string{"docs/index.md", "docs/user's guide.md"}) ||
		!slices.Equal(v.Together[0].When, []string{"docs/**"}) || !slices.Equal(v.Reach[0].From, []string{"api/**"}) ||
		!s.Enabled || s.CheckContext || !slices.Equal(s.Require[0].Skills, []string{"other"}) {
		t.Fatalf("wrong scopes: %s", out)
	}
}

func TestReviewRequiresExplicitDisableForLastSkill(t *testing.T) {
	const input = `version=1
[guard.skills]
enabled=true # retain
on_missing='deny'
[[guard.skills.require]]
name='docs'
skills=['argos']
files=['*.md']
`
	edits := []RuleEdit{{ID: "guard.skills.require/docs", Remove: true}}
	if out, err := Review([]byte(input), edits); err == nil || out != nil {
		t.Fatalf("implicitly disabled a check: %s", out)
	}
	edits = append(edits, RuleEdit{ID: "guard.skills.enabled", Values: []string{"false"}})
	out, err := Review([]byte(input), edits)
	if err != nil || string(out) != strings.Replace(input[:strings.Index(input, "[[")], "true", "false", 1) {
		t.Fatalf("disabling the last requirement: %q, %v", out, err)
	}
}

func TestReviewPreservesImplicitVerify(t *testing.T) {
	const input = "version=1\n[[verify.frozen]]\nname='old'\nfiles=['old']\n[guard]\n"
	out, err := Review([]byte(input), []RuleEdit{{ID: "verify.frozen/old", Remove: true}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(FileName, out)
	if err != nil || c.Verify == nil || len(c.Verify.Frozen) != 0 || !c.Verify.SecretsEnabled() {
		t.Fatalf("lost verification with the last rule: %q, %v", out, err)
	}
}

func TestReviewRejectsAmbiguousOrUnsafeEdits(t *testing.T) {
	const rule = "[[verify.frozen]]\nname='old'\nfiles=['old']\n"
	drop := RuleEdit{ID: "verify.frozen/old", Remove: true}
	for _, tc := range []struct {
		input string
		edits []RuleEdit
	}{
		{rule, []RuleEdit{drop, drop}},
		{rule + rule, []RuleEdit{drop}},
		{rule + "extra=true", []RuleEdit{drop}},
		{strings.Replace(rule, "name=", "Name=", 1), []RuleEdit{drop}},
		{rule + "Name='other'", []RuleEdit{drop}},
		{strings.Replace(rule, "verify", "Verify", 1), []RuleEdit{drop}},
		{"[verify]\nfrozen=[{name='old',files=['old']}]", []RuleEdit{drop}},
		{rule, []RuleEdit{{ID: "verify.frozen/old"}}},
		{rule, []RuleEdit{{ID: "verify.frozen/old", Values: []string{"../outside"}}}},
		{rule, []RuleEdit{{ID: "verify.frozen/missing", Remove: true}}},
		{rule, []RuleEdit{{ID: "verify.frozen/old", Remove: true, Values: []string{"new"}}}},
		{rule, []RuleEdit{{ID: "verify.root", Values: []string{"src/"}}}},
		{"[verify]\nroot=['a']", []RuleEdit{{ID: "verify.root", Remove: true}}},
		{"[verify]\nroot=['a']\nRoot=['b']", []RuleEdit{{ID: "verify.root", Values: []string{"src/"}}}},
		{"[guard.skills]\nenabled=false", []RuleEdit{{ID: "guard.skills.enabled", Values: []string{"true"}}}},
	} {
		if out, err := Review([]byte("version=1\n[guard]\n"+tc.input), tc.edits); err == nil || out != nil {
			t.Errorf("accepted %v on %s: %q", tc.edits, tc.input, out)
		}
	}
}
