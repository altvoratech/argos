package config

import (
	"strings"
	"testing"
)

func TestGuardDenyValidation(t *testing.T) {
	const base = "version = 1\n[[guard.deny]]\nenabled = false\n"
	for _, invalid := range []string{
		`files=["x"]`, "name='a/b'\nfiles=['x']",
		"name='x'\nfiles=['x']\n[[guard.deny]]\nname='x'\ncommand='foo'",
	} {
		if _, err := load(t, base+invalid); err == nil {
			t.Errorf("accepted invalid name: %s", invalid)
		}
	}
	for _, invalid := range []string{
		"", `except=["x"]`, `files=[]`, `files=[""]`, `files=["../x"]`,
		"files=[]\npattern='x'", "pattern='x'\nexcept=['/tmp']",
		"files=['x']\npattern=''", `command=""`, `pattern="("`, `command="["`,
		"files=['x']\non=[]", "files=['x']\non=['rename']", "pattern='x'\non=['write','delete']",
		"pattern='x'\non=['read']", "pattern='x'\non=['execute']",
		"command='x'\nfiles=['x']", "command='x'\nexcept=['x']", "command='x'\npattern='x'",
		"command='x'\non=[]", "command='x'\non=['write']", "command='x'\non=['execute','read']",
	} {
		if _, err := load(t, base+"name='ban'\n"+invalid); err == nil {
			t.Errorf("accepted invalid disabled rule: %s", invalid)
		}
	}
}

func TestSkillRuleValidation(t *testing.T) {
	const base = `version = 1
[guard.skills]
enabled = true
max_age = "2h"
on_compact = "invalidate"
max_uses = 2
`
	const rule = `[[guard.skills.require]]
name = "database"
files = ["db/**"]
skills = ["sql"]
`
	for _, invalid := range []string{
		base, base + rule + rule, base + rule + `on=[]`, base + rule + `on=["delete"]`,
		base + "on_missing='allow'\n" + rule,
		strings.Replace(base+rule, "invalidate", "ignore", 1),
		strings.Replace(base+rule, "2h", "-1s", 1),
		strings.Replace(base+rule, "= 2\n", "= -1\n", 1),
		strings.Replace(base+rule, `"sql"`, `"../unsafe"`, 1),
		strings.Replace(base+rule, `"sql"`, `"a--b"`, 1),
		strings.Replace(base+rule, `"sql"`, `"sql", "sql"`, 1),
		strings.Replace(base+rule, `"db/**"`, `"/etc/*"`, 1),
		strings.Replace(base+rule, `"db/**"`, ``, 1),
	} {
		if _, err := load(t, invalid); err == nil {
			t.Errorf("invalid rule accepted: %s", invalid)
		}
	}
}
