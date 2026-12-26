package setup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func put(t *testing.T, p *Plan, rel, text string) {
	t.Helper()
	if err := p.Put(rel, []byte(text)); err != nil {
		t.Fatal(err)
	}
}

func checkFile(t *testing.T, name, want string) os.FileInfo {
	t.Helper()
	if b, err := os.ReadFile(name); err != nil || string(b) != want {
		t.Fatalf("%s: got %q, %v; want %q", name, b, err, want)
	}
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestPlanDefersWritesAndPreservesPermissions(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "config")
	if err := os.WriteFile(file, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o750); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(root, "other")
	if err := os.Link(file, other); err != nil {
		t.Fatal(err)
	}
	p := New(root)
	if err := p.Put("config", []byte("blind")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("unreviewed overwrite: %v", err)
	}
	data, err := p.Read("config")
	if err != nil || string(data) != "old" {
		t.Fatalf("read: %q, %v", data, err)
	}
	data[0] = 'O'
	if err := p.Put("config", data); err != nil {
		t.Fatal(err)
	}
	data[1] = 'L'
	put(t, p, "a/b/empty", "")
	checkFile(t, file, "old")
	if _, err := os.Stat(filepath.Join(root, "a")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("directories before confirmation: %v", err)
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if mode := checkFile(t, file, "Old").Mode().Perm(); mode != 0o750 {
		t.Fatalf("replacement mode %o", mode)
	}
	checkFile(t, other, "old")
	if b, err := New(root).Read("a/b/empty"); err != nil || b == nil || len(b) != 0 {
		t.Fatalf("empty file treated as absent: %v, %v", b, err)
	}
}

func TestUserPlanOnlyRestrictsNewPaths(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "existing")
	if err := os.Mkdir(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(parent, "config")
	if err := os.WriteFile(file, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o640); err != nil {
		t.Fatal(err)
	}
	p := NewUser(root)
	if _, err := p.Read("existing/config"); err != nil {
		t.Fatal(err)
	}
	put(t, p, "existing/config", "updated")
	put(t, p, "existing/a/b/settings", "private")
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if mode := checkFile(t, file, "updated").Mode().Perm(); mode != 0o640 {
		t.Fatalf("replacement mode %o", mode)
	}
	if mode := checkFile(t, filepath.Join(parent, "a/b/settings"), "private").Mode().Perm(); mode != 0o600 {
		t.Fatalf("new file mode %o", mode)
	}
	for dir, want := range map[string]os.FileMode{"existing": 0o755, "existing/a": 0o700, "existing/a/b": 0o700} {
		info, err := os.Stat(filepath.Join(root, dir))
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != want {
			t.Errorf("%s: mode %o, want %o", dir, mode, want)
		}
	}
}

func TestPlanRemoveRequiresReviewAndOnlyUnlinksSelectedFile(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "agent")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "hook")
	if err := os.WriteFile(file, []byte("installed"), 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(root, "other")
	if err := os.Link(file, other); err != nil {
		t.Fatal(err)
	}
	p := NewUser(root)
	if err := p.Remove("agent/hook"); err == nil {
		t.Fatal("scheduled an unreviewed deletion")
	}
	if _, err := p.Read("missing"); err != nil {
		t.Fatal(err)
	}
	if err := p.Remove("missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remove missing input: %v", err)
	}
	if _, err := p.ReadLimit("agent/hook", 20); err != nil {
		t.Fatal(err)
	}
	if err := p.Remove("agent/hook"); err != nil {
		t.Fatal(err)
	}
	checkFile(t, file, "installed")
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("expected empty agent directory: %v, %v", entries, err)
	}
	checkFile(t, other, "installed")
}

func TestPlanRefusesEscapesAndLinks(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "real"), 0o700); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"alias": "real", "dangling": "absent"} {
		if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	p := New(root)
	for _, rel := range []string{"../file", "x/../../file", filepath.Join(root, "abs"), "real", "alias/file", "dangling", "dangling/file"} {
		if _, err := p.Read(rel); err == nil {
			t.Errorf("read %q", rel)
		}
		if err := p.Put(rel, []byte("new")); err == nil {
			t.Errorf("scheduled %q", rel)
		}
		if err := p.Remove(rel); err == nil {
			t.Errorf("scheduled removal of %q", rel)
		}
	}
	put(t, p, "missing/file", "new")
	if err := os.Symlink("real", filepath.Join(root, "missing")); err != nil {
		t.Fatal(err)
	}
	if err := p.Apply(); err == nil {
		t.Fatal("accepted a link introduced after preview")
	}
	if _, err := os.Stat(filepath.Join(root, "real/file")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wrote through parent symlink: %v", err)
	}
}

func TestPlanRefusesStaleInputs(t *testing.T) {
	for _, tc := range []struct{ name, before, after string }{
		{"read only", "old", "now"},
		{"edited", "old", "now"},
		{"pending deletion", "old", "now"},
		{"removed", "old", ""},
		{"appeared", "", "now"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, "config")
			if tc.before != "" {
				if err := os.WriteFile(file, []byte(tc.before), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			p := New(root)
			put(t, p, "guides/nested/guide", "generated")
			if _, err := p.Read("config"); err != nil {
				t.Fatal(err)
			}
			if tc.name == "pending deletion" {
				if err := p.Remove("config"); err != nil {
					t.Fatal(err)
				}
			} else if tc.name != "read only" {
				put(t, p, "config", "proposed")
			}
			if tc.after == "" {
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(file, []byte(tc.after), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := p.Apply(); err == nil {
				t.Fatal("applied a stale preview")
			}
			if _, err := os.Stat(filepath.Join(root, "guides")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("left partial output: %v", err)
			}
			if tc.after != "" {
				checkFile(t, file, tc.after)
			} else if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("recreated deleted input: %v", err)
			}
		})
	}
}

func TestPlanRollsBackOnDestinationConflict(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "config")
	if err := os.WriteFile(file, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := checkFile(t, file, "original")
	p := New(root)
	if _, err := p.Read("config"); err != nil {
		t.Fatal(err)
	}
	put(t, p, "config", "updated")
	removed := filepath.Join(root, "obsolete")
	if err := os.WriteFile(removed, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	original := checkFile(t, removed, "keep")
	if _, err := p.Read("obsolete"); err != nil {
		t.Fatal(err)
	}
	if err := p.Remove("obsolete"); err != nil {
		t.Fatal(err)
	}
	put(t, p, "guide", "generated")
	// Both look absent in the preview, but installing either would block the other.
	put(t, p, "hooks", "a file")
	put(t, p, "hooks/settings", "needs a directory")
	if err := p.Apply(); err == nil {
		t.Fatal("accepted conflicting outputs")
	}
	if !os.SameFile(before, checkFile(t, file, "original")) {
		t.Fatal("lost original file on rollback")
	}
	if !os.SameFile(original, checkFile(t, removed, "keep")) {
		t.Fatal("lost deleted file on rollback")
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 2 {
		t.Fatalf("left partial files: %v, %v", entries, err)
	}
}

func TestReadLimitAndUnchangedFile(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "guide")
	if err := os.WriteFile(file, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := checkFile(t, file, "data")
	p := New(root)
	if _, err := p.ReadLimit("guide", 3); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("accepted oversized guide: %v", err)
	}
	if _, err := p.ReadLimit("guide", 4); err != nil {
		t.Fatal(err)
	}
	put(t, p, "guide", "data")
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, checkFile(t, file, "data")) {
		t.Fatal("rewrote an unchanged file")
	}
}
