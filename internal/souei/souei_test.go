package souei

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFindSouei(t *testing.T) {
	root, bin := t.TempDir(), t.TempDir()
	t.Chdir(root)
	t.Setenv("PATH", bin)
	if _, err := Find("."); !errors.Is(err, ErrMissing) {
		t.Fatalf("no installation: %v", err)
	}

	// npm installs a .cmd shim on Windows and runs no file without an extension.
	windows, ext := runtime.GOOS == "windows", ""
	if windows {
		ext = ".cmd"
	}
	global := filepath.Join(bin, "souei"+ext)
	if err := os.WriteFile(global, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := Find("."); err != nil || got != global {
		t.Fatalf("PATH installation: %q %v", got, err)
	}

	broken := func() {
		t.Helper()
		if got, err := Find("."); got != "" || err == nil || errors.Is(err, ErrMissing) {
			t.Fatalf("broken installation masked: %q %v", got, err)
		}
	}
	local := filepath.Join(root, "node_modules", ".bin", "souei"+ext)
	if err := os.MkdirAll(filepath.Dir(local), 0o700); err != nil {
		t.Fatal(err)
	}
	if !windows {
		if err := os.Symlink("missing", local); err != nil {
			t.Fatal(err)
		}
		broken()
		if err := os.Remove(local); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(local, 0o700); err != nil {
		t.Fatal(err)
	}
	broken()
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll("node_modules/@altvoratech/souei", 0o700); err != nil {
		t.Fatal(err)
	}
	broken()
	// The script that npm writes beside the shim does not run on Windows.
	if err := os.WriteFile(strings.TrimSuffix(local, ext), []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	broken()
	if windows {
		if err := os.WriteFile(local, []byte("@exit /b 0\r\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	} else if err := os.Chmod(local, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := Find("."); err != nil || got != local {
		t.Fatalf("project installation: %q %v", got, err)
	}
}

func TestSoueiReportNames(t *testing.T) {
	out, project := t.TempDir(), t.TempDir()
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(out, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := loadMap(out, project); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing reports: %v", err)
	}
	write("project-map.json", `{"meta":{"version":1},"files":{"old.ts":{}}}`)
	if m, err := loadMap(out, project); err != nil || m.Files["old.ts"] == nil {
		t.Fatalf("legacy report: %v %v", m, err)
	}
	write("souei.json", `{"meta":{"version":1},"files":{"new.ts":{"orphan":true}}}`)
	if m, err := loadMap(out, project); err != nil || m.Files["new.ts"] == nil || !m.Files["new.ts"].Orphan || m.Files["old.ts"] != nil {
		t.Fatalf("current report should take precedence: %v %v", m, err)
	}
	for _, bad := range []string{
		`{`, `{"meta":{"version":2},"files":{}}`, `{"meta":{"version":1}}`,
		`{"meta":{"version":1},"files":{"a.ts":null}}`,
		`{"meta":{"version":1},"files":{"../outside.ts":{}}}`,
	} {
		write("souei.json", bad)
		if _, err := loadMap(out, project); err == nil {
			t.Errorf("invalid report masked by the legacy file: %s", bad)
		}
	}
}
