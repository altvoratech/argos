package cli

import (
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const structureRules = `
structure = true
entry_points = ["scripts/**"]
[[verify.place]]
name = "routes"
files = ["app/**/page.tsx"]
in = ["app/[locale]/**"]
[[verify.reach]]
name = "public-without-admin"
from = ["app/[locale]/(public)/**"]
to = ["admin/**"]
through = ["api.ts"]
message = "Go through api.ts."
[[verify.variables]]
name = "themes"
file = "app/theme.css"
selectors = [":root", ".dark"]
except = ["--radius"]
[[area]]
name = "database"
files = ["db.ts"]
`

func needsSouei(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("souei"); err != nil {
		t.Skip("souei is not installed")
	}
}

func TestVerifyStructure(t *testing.T) {
	needsSouei(t)
	r := newRepo(t, structureRules)
	page := "app/[locale]/(public)/page.tsx"
	r.write("db.ts", "export const db = 1;\n")
	r.write("admin/panel.ts", "import { db } from '../db';\nexport const panel = db; export type Panel = number;\n")
	r.write("api.ts", "export { panel } from './admin/panel';\n")
	r.write("lib.ts", "export const lib = 1;\n")
	r.write(page, "import { panel } from '../../../api';\nimport { lib } from '../../../lib';\nexport default function P() { return <p>{panel}{lib}</p> }\n")
	r.write("app/theme.css", ":root { --a: 1; --radius: 2; }\n.dark { --a: 2; }\n@media print { :root { --print: 1; } }\n")
	r.write("scripts/run.ts", "console.log(1);\n")
	r.expect(r.broken())
	r.git("commit", "-qm", "base")
	base := r.git("rev-parse", "HEAD")
	reset := func() { r.git("reset", "-q", "--hard") }

	r.write("app/(admin)/page.tsx", "export default function P() { return null }\n")
	r.expect(r.broken(), "place/routes app/(admin)/page.tsx")
	reset()
	r.write("lib.ts", "import { panel } from './admin/panel';\nexport const lib = panel;\n")
	r.expect(r.broken(), "reach/public-without-admin "+page)
	reset()
	r.write("lib.ts", "import type { Panel } from './admin/panel';\nexport const lib: Panel = 1;\n")
	r.expect(r.broken())
	reset()
	r.write("lib.ts", "import { gone } from './gone';\nexport const lib = gone;\n")
	r.expect(r.broken(), "structure/unresolved lib.ts")
	reset()
	r.write("db.ts", "import { panel } from './admin/panel';\nexport const db = () => panel;\n")
	r.expect(r.broken(), "structure/cycles admin/panel.ts")
	reset()
	r.write("db.ts", "import type { Panel } from './admin/panel';\nexport const db: Panel = 1;\n")
	r.expect(r.broken())
	reset()
	r.write(page, "export default function P() { return null }\n")
	r.expect(r.broken(), "structure/orphans api.ts", "structure/orphans lib.ts")
	reset()
	r.write("app/theme.css", ":root { --a: 1; --ink: 3; }\n.dark { --a: 2; }\n")
	r.expect(r.broken(), "variables/themes app/theme.css:2")

	// What was already wrong does not block, unless it is asked for or gets worse.
	r.git("commit", "-qm", "divergence")
	r.write("app/theme.css", ":root { --a: 1; --ink: 4; }\n.dark { --a: 2; }\n")
	r.expect(r.broken())
	r.expect(r.broken("--all"), "variables/themes app/theme.css:2")
	r.expect(r.broken("--range", base+"..HEAD"), "variables/themes app/theme.css:2")
	r.write("app/theme.css", ":root { --a: 1; --ink: 4; --paper: 1; }\n.dark { --a: 2; }\n")
	r.expect(r.broken(), "variables/themes app/theme.css:2")
	r.git("commit", "-qm", "worse\n\nArgos-Allow: variables/themes - the dark theme comes next")
	r.expect(r.broken("--range", base+"..HEAD"))

	// The rules read Git and not the disk.
	os.WriteFile("lib.ts", []byte("import './gone';\n"), 0o600)
	r.expect(r.broken())
	reset()

	// A push compares with what the remote has, also for a new branch.
	remote := t.TempDir()
	r.git("init", "-q", "--bare", remote)
	r.git("remote", "add", "origin", remote)
	r.git("push", "-q", "origin", "main")
	r.git("checkout", "-qb", "side")
	r.write("app/(admin)/page.tsx", "export default function P() { return null }\n")
	r.git("commit", "-qm", "page")
	stdin(t, "refs/heads/side "+r.git("rev-parse", "HEAD")+" refs/heads/side "+strings.Repeat("0", 40)+"\n")
	r.expect(r.broken("--push"), "place/routes app/(admin)/page.tsx")
}

func TestVerifyStructureNeedsSouei(t *testing.T) {
	r := newRepo(t, "structure = true\n")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	os.Symlink(git, bin+"/git")
	t.Setenv("PATH", bin)
	r.write("a.ts", "1\n")
	if _, err := output(t, "verify"); err == nil || !strings.Contains(err.Error(), "npm install") {
		t.Errorf("without Souei: %v", err)
	}
	r.expect(r.broken("secrets")) // Does not need it.
}

func TestImpact(t *testing.T) {
	needsSouei(t)
	r := newRepo(t, structureRules)
	r.write("db.ts", "export const db = 1;\n")
	r.write("lib.ts", "import { db } from './db';\nexport const lib = db;\n")
	r.write("alone.ts", "export const alone = 1;\n")
	r.write("app/page.tsx", "import { lib } from '../lib';\nexport default function P() { return <p>{lib}</p> }\n")
	r.git("commit", "-qm", "base")
	measure := func(args ...string) impact {
		t.Helper()
		out, err := output(t, append([]string{"impact", "--json"}, args...)...)
		var result impact
		if err != nil || json.Unmarshal([]byte(out), &result) != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return result
	}
	os.WriteFile("lib.ts", []byte("import { db } from './db';\nexport const lib = db + 1;\n"), 0o600)
	got := measure()
	if !slices.Equal(got.Changed, []string{"lib.ts"}) || !slices.Equal(got.Pages, []string{"app/page.tsx"}) ||
		!slices.Equal(got.Areas[0].Uses, []string{"lib.ts", "db.ts"}) || len(got.Areas[0].UsedBy) > 0 {
		t.Errorf("change on the disk: %+v", got)
	}
	if got := measure("db.ts"); !slices.Equal(got.Areas[0].Changed, []string{"db.ts"}) || len(got.Pages) != 1 {
		t.Errorf("a file of the area: %+v", got)
	}
	if got := measure("alone.ts"); len(got.Pages) > 0 || len(got.Areas[0].Uses) > 0 {
		t.Errorf("a file without connections: %+v", got)
	}
	if _, err := output(t, "impact", "gone.ts"); err == nil {
		t.Error("accepted a file that does not exist")
	}
	if _, err := os.Stat("project-map"); err == nil {
		t.Error("impact wrote to the project")
	}
}
