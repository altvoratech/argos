package souei

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestProjectContextDependents(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	installContextSouei(t, `
[ "$1" = scan ] && [ "$2" = --no-history ] && [ "$3" = --out ] && [ "$4" != "$5" ] || exit 1
printf '%s' '{"meta":{"version":1},"files":{
  "a":{"importedBy":["z","b","unmapped","../escape"]},
  "b":{"importedBy":["z","./alias"]},
  "z":{"importedBy":["a","src/c"]},
  "src/c":{"importedBy":["z"]},
  "./alias":{},"other":{}
}}' > "$4/souei.json"
`)
	got, err := ProjectContext(t.Context(), ".", []string{"b", "a", "b", "deleted"})
	if err != nil || got.Files != 6 || !slices.Equal(got.Affected, []string{"src/c", "z"}) || got.History != nil {
		t.Fatalf("context = %+v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "souei")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected report directory: %v", err)
	}
}

func TestProjectContextHistory(t *testing.T) {
	root := t.TempDir()
	out := filepath.Join(root, "souei", "out")
	if err := os.MkdirAll(out, 0o700); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(out, "souei.db")
	if err := os.WriteFile(db, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REPORT", filepath.Join(out, "souei.json"))
	installContextSouei(t, `
case "$1" in
scan)
  [ "$MODE" != scan ] || { echo SECRET; exit 1; }
  printf '%s' '{"meta":{"version":1},"files":{}}' > "$4/souei.json"
  exit 0;;
esac
[ "$2" = --input ] && [ "$3" = "$REPORT" ] || exit 1
case "$1" in
history)
  [ "$MODE" != history ] || { echo SECRET >&2; exit 1; }
  [ "$MODE" != invalid ] || { echo SECRET; exit 0; }
  echo '#5  scan  2026-01-01  SECRET'
  echo 'continuation of SECRET'
  printf '%080000d\n' 0
  echo '#6  git   2026-01-02  SECRET'
  [ "$MODE" = single ] || echo '#7  scan  2026-01-03  SECRET';;
diff)
  [ "$4" = 5 ] && [ "$5" = 7 ] || exit 1
  [ "$MODE" != diff ] || { echo SECRET >&2; exit 1; }
  [ "$MODE" != malformed ] || { echo SECRET; exit 0; }
  printf '+ SECRET\n- SECRET\n~ SECRET [component]\n~ SECRET\n';;
*) exit 1;;
esac
`)
	for mode, want := range map[string]string{
		"single": "Saved scan #5",
		"pair":   "Saved scans #5 to #7: 1 added, 1 removed, 2 modified",
	} {
		t.Setenv("MODE", mode)
		got, err := ProjectContext(t.Context(), root, nil)
		if err != nil || !slices.Equal(got.History, []string{want}) {
			t.Errorf("%s: history = %v, %v", mode, got.History, err)
		}
	}
	for _, mode := range []string{"scan", "history", "diff", "invalid", "malformed"} {
		t.Setenv("MODE", mode)
		got, err := ProjectContext(t.Context(), root, nil)
		if err == nil || strings.Contains(err.Error(), "SECRET") || got.History != nil {
			t.Errorf("%s: history = %v, %v", mode, got.History, err)
		}
	}
	other := t.TempDir()
	dirLink(t, out, filepath.Join(other, "souei"))
	if _, err := savedHistory(t.Context(), "", other); err == nil {
		t.Error("followed a linked report directory")
	}
}

// dirLink links a directory. Windows uses a junction, which needs no privilege.
func dirLink(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		return
	}
	if out, err := exec.Command(os.Getenv("ComSpec"), "/d", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
}

// installContextSouei puts a fake Souei on PATH. Windows reaches the script through a
// .cmd shim, as npm installs it, and runs it with the sh of Git.
func installContextSouei(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	files := map[string]string{"souei": "#!/bin/sh\n" + script}
	if runtime.GOOS == "windows" {
		sh, err := exec.LookPath("sh")
		if err != nil {
			t.Fatal(err)
		}
		files["souei.cmd"] = "@\"" + sh + "\" \"%~dp0souei\" %*\r\n"
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
}
