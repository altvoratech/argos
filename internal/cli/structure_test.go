package cli

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/altvoratech/argos/internal/souei"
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
`

func soueiRepo(t *testing.T, rules string) gitRepo {
	t.Helper()
	// Resolve from the checkout before moving into the disposable project.
	program, err := souei.Find("../..")
	if errors.Is(err, souei.ErrMissing) {
		t.Skip("souei is not installed")
	}
	if err != nil {
		t.Fatal(err)
	}
	r := newRepo(t, rules)
	r.write(".gitignore", "node_modules/\n")
	if err := os.MkdirAll("node_modules/.bin", 0o700); err != nil {
		t.Fatal(err)
	}
	// npm installs a .cmd shim on Windows, where a link needs a privilege.
	if runtime.GOOS == "windows" {
		stubTool(t, "node_modules/.bin/souei", "", "@call \""+program+"\" %*")
	} else if err := os.Symlink(program, "node_modules/.bin/souei"); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestVerifyStructure(t *testing.T) {
	r := soueiRepo(t, structureRules)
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
	// Hosts load direct extensions, not their helpers. Imports are still checked.
	for _, dir := range []string{".omp/extensions/", ".pi/extensions/", ".opencode/plugins/"} {
		r.write(dir+"guard.ts", "import { start } from './missing';\nexport default start;\n")
		r.write(dir+"review.js", "export default function review() {}\n")
		r.write(dir+"lib/help.ts", "export const help = 1;\n")
		r.expect(r.broken(), "structure/orphans "+dir+"lib/help.ts", "structure/unresolved "+dir+"guard.ts")
		reset()
	}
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

func TestInitSoueiIsOptional(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"default", []string{"init"}},
		{"opt-in", []string{"init", "--souei"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t, "")
			if err := os.Remove("argos.toml"); err != nil {
				t.Fatal(err)
			}
			// The presence of a project installation must not opt the user in.
			stubTool(t, "node_modules/.bin/souei", "exit 1", "exit /b 1")
			if _, err := output(t, tc.args...); err != nil {
				t.Fatal(err)
			}
			r.write("a.ts", "export const a = 1\n")
			if tc.name == "default" {
				r.expect(r.broken())
				if out, err := output(t, "doctor"); err != nil || strings.Contains(out, " Souei:") {
					t.Fatalf("unrequested integration: %q %v", out, err)
				}
			} else {
				if _, err := output(t, "verify"); err == nil || !strings.Contains(err.Error(), "souei scan") {
					t.Fatalf("requested structure checks must fail if the scan fails: %v", err)
				}
				r.expect(r.broken("secrets"))
			}
		})
	}
}

func TestSoueiOptIn(t *testing.T) {
	r := soueiRepo(t, "")
	if err := os.Remove("argos.toml"); err != nil {
		t.Fatal(err)
	}
	if _, err := output(t, "init", "--souei"); err != nil {
		t.Fatal(err)
	}
	r.write("app/page.tsx", "import { title } from '../lib';\nexport default function Page() { return <p>{title}</p> }\n")
	r.expect(r.broken(), "structure/unresolved app/page.tsx")
	r.write("lib.ts", "export const title = 'Home';\n")
	r.expect(r.broken())
}

func TestVerifyStructureNeedsSouei(t *testing.T) {
	r := newRepo(t, "structure = true\n")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	// Git's own folder on Windows has no Souei; elsewhere it may share one.
	bin := filepath.Dir(git)
	if runtime.GOOS != "windows" {
		bin = t.TempDir()
		if err := os.Symlink(git, bin+"/git"); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	r.write("a.ts", "1\n")
	if _, err := output(t, "verify"); err == nil || !strings.Contains(err.Error(), "npm install") {
		t.Errorf("without Souei: %v", err)
	}
	r.expect(r.broken("secrets")) // Does not need it.
}

func TestImpact(t *testing.T) {
	r := soueiRepo(t, `structure = false
[[area]]
name = "database"
files = ["db.ts"]
`)
	r.write("db.ts", "export const db = 1;\n")
	r.write("lib.ts", "import { db } from './db';\nexport const lib = db;\n")
	r.write("alone.ts", "export const alone = 1;\n")
	r.write("app/page.tsx", "import { lib } from '../lib';\nexport default function P() { return <p>{lib}</p> }\n")
	r.expect(r.broken()) // No orphan check for alone.ts; impact opts in separately.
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
	for _, dir := range []string{"project-map", "souei"} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("impact left reports in %s: %v", dir, err)
		}
	}
}
