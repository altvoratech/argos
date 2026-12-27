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
