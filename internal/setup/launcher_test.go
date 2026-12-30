package setup

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestHookCommandBindsInstalledExecutable(t *testing.T) {
	root := t.TempDir()
	install := func(file, name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("#!/bin/sh\necho "+name+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	run := func(command, want string) {
		t.Helper()
		cmd := exec.Command("sh", "-c", "exec "+command)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil || string(out) != want+"\n" {
			t.Fatalf("launcher output %q, %v; want %s", out, err, want)
		}
	}
	local := filepath.Join(root, "node_modules/@altvoratech/argos-linux-x64/bin/argos")
	install(local, "platform")
	install(filepath.Join(root, "node_modules/.bin/argos"), "unrelated")
	if _, err := hookCommand(New(root), local); err == nil {
		t.Fatal("used .bin or the platform binary without the scoped launcher")
	}
	launcher := filepath.Join(root, npmLauncher)
	install(launcher, "project")
	p := New(root)
	command, err := hookCommand(p, local)
	if err != nil || strings.Contains(command, root) {
		t.Fatalf("non-portable npm command: %q, %v", command, err)
	}
	run(command, "project")
	install(launcher, "changed")
	if err := p.Apply(); err == nil {
		t.Fatal("accepted a launcher changed after preview")
	}

	// Windows runs only names with an extension.
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	// An unrelated local package must not shadow a native installation.
	native := filepath.Join(t.TempDir(), "user's Argos $(echo expanded)"+exe)
	install(native, "native")
	command, err = hookCommand(New(root), native)
	if err != nil {
		t.Fatal(err)
	}
	run(command, "native")
	cached := filepath.Join(root, "_npx/cache/node_modules/argos"+exe)
	install(cached, "temporary")
	if _, err := hookCommand(New(root), cached); err == nil {
		t.Fatal("bound a Git hook to the npx cache")
	}
}
