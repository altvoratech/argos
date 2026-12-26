package config

import (
	"strings"
	"testing"
)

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
