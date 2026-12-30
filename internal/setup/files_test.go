package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/altvoratech/argos/internal/privatefile"
)

// DirLink links a directory. Windows uses a junction, which needs no privilege.
// A relative target is relative to the folder of the link.
func DirLink(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		return
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(link), target)
	}
	if out, err := exec.Command("cmd", "/d", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
}

func checkPrivate(t *testing.T, path string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !privatefile.Private(f, info) || filepath.Separator != '\\' && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected private file: %v, %v", info, err)
	}
}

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
	if mode := checkFile(t, file, "Old").Mode().Perm(); mode != checkFile(t, other, "old").Mode().Perm() {
		t.Fatalf("replacement mode %o", mode)
	}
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
	if mode := checkFile(t, file, "updated").Mode().Perm(); filepath.Separator != '\\' && mode != 0o640 {
		t.Fatalf("replacement mode %o", mode)
	}
	settings := filepath.Join(parent, "a/b/settings")
	checkFile(t, settings, "private")
	checkPrivate(t, settings)
	if filepath.Separator == '\\' {
		checkPrivate(t, file)
		return // Directory modes are POSIX-only.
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
		DirLink(t, target, filepath.Join(root, link))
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
	DirLink(t, "real", filepath.Join(root, "missing"))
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

func TestReviewBackupRoundTrip(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	const file = "reviews/first"
	const guide = ".agents/skills/argos/SKILL.md"
	const script = ".claude/skills/build-v2/.assets/run"
	const doc = ".agents/skills/old/SKILL.md"
	seed := New(root)
	put(t, seed, "argos.toml", "old config")
	put(t, seed, script, "run this")
	put(t, seed, doc, "")
	if err := seed.Apply(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, script), 0o751); err != nil {
		t.Fatal(err)
	}

	p, store := New(root), NewUser(home)
	for _, name := range []string{"argos.toml", script, doc} {
		if _, err := p.ReadLimit(name, 1024); err != nil {
			t.Fatal(err)
		}
		if name != "argos.toml" {
			if err := p.Remove(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	put(t, p, "argos.toml", "new config")
	put(t, p, guide, "new guide")
	if err := p.PlanReviewBackup(store, file); err != nil {
		t.Fatal(err)
	}
	if err := store.Apply(); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(home, file)
	checkPrivate(t, backup)
	if err := p.PlanReviewBackup(NewUser(home), file); !errors.Is(err, os.ErrExist) {
		t.Fatalf("reused review snapshot: %v", err)
	}
	if err := p.Apply(); err != nil {
		t.Fatal(err)
	}

	// A user-created replacement must be protected even if it is empty.
	if err := os.WriteFile(filepath.Join(root, doc), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	restore := New(root)
	if _, err := restore.PlanReviewRestore(NewUser(home), file); err == nil {
		t.Fatal("accepted a recreated skill")
	}
	for path := range restore.Pending() {
		t.Fatalf("partial rollback planned for %s", path)
	}
	if err := os.Remove(filepath.Join(root, doc)); err != nil {
		t.Fatal(err)
	}
	paths, err := restore.PlanReviewRestore(NewUser(home), file)
	if err != nil || !slices.Equal(paths, []string{"argos.toml", script, doc, guide}) {
		t.Fatalf("restore preview: %v, %v", paths, err)
	}
	if err := restore.Apply(); err != nil {
		t.Fatal(err)
	}
	checkFile(t, filepath.Join(root, "argos.toml"), "old config")
	checkFile(t, filepath.Join(root, doc), "")
	if mode := checkFile(t, filepath.Join(root, script), "run this").Mode().Perm(); filepath.Separator != '\\' && mode != 0o751 {
		t.Fatalf("restored script mode: %o", mode)
	}
	if _, err := os.Stat(filepath.Join(root, guide)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("new guide still present: %v", err)
	}
}

func TestSetupBackupDoesNotRestoreIntegrations(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	p, store := New(root), NewUser(home)
	put(t, p, "argos.toml", "version=1\n[verify]\n")
	put(t, p, ".agents/skills/argos/SKILL.md", "new guide")
	put(t, p, ".claude/settings.json", "{}")
	if err := p.PlanSetupBackup(store, "review"); err != nil {
		t.Fatal(err)
	}
	for _, plan := range []*Plan{store, p} {
		if err := plan.Apply(); err != nil {
			t.Fatal(err)
		}
	}
	restore := New(root)
	paths, err := restore.PlanReviewRestore(NewUser(home), "review")
	if err != nil || !slices.Equal(paths, []string{"argos.toml", ".agents/skills/argos/SKILL.md"}) {
		t.Fatalf("unexpected restoration: %v %v", paths, err)
	}
	if err := restore.Apply(); err != nil {
		t.Fatal(err)
	}
	checkFile(t, filepath.Join(root, ".claude/settings.json"), "{}")
}

func TestReviewRejectsEditedOutputAndCorruptBackup(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	const guide = ".agents/skills/argos/references/documentation.md"
	p, store := New(root), NewUser(home)
	put(t, p, guide, "generated")
	if err := p.PlanReviewBackup(store, "review"); err != nil {
		t.Fatal(err)
	}
	for _, plan := range []*Plan{store, p} {
		if err := plan.Apply(); err != nil {
			t.Fatal(err)
		}
	}
	restore := New(root)
	if _, err := restore.PlanReviewRestore(NewUser(home), "review"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, guide)
	if err := os.WriteFile(path, []byte("my edits"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := restore.Apply(); err == nil {
		t.Fatal("deleted a guide edited after preview")
	}
	if _, err := New(root).PlanReviewRestore(NewUser(home), "review"); err == nil {
		t.Fatal("accepted an edited guide")
	}
	checkFile(t, path, "my edits")
	if err := os.WriteFile(path, []byte("generated"), 0o600); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(home, "review")
	// A newly created file inherits the directory ACL on Windows.
	original := backup + ".original"
	if err := os.Rename(backup, original); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(original)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backup, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(backup, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := New(root).PlanReviewRestore(NewUser(home), "review"); err == nil {
		t.Fatal("accepted a public backup")
	}
	if err := os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(original, backup); err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err := os.WriteFile(backup, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(root).PlanReviewRestore(NewUser(home), "review"); err == nil {
		t.Fatal("accepted a corrupted backup")
	}
}

func TestReviewRejectsUnsafeArchiveEntries(t *testing.T) {
	root, home := t.TempDir(), t.TempDir()
	DirLink(t, t.TempDir(), filepath.Join(root, ".claude"))
	for _, path := range []string{
		".git/config", ".agents/skills/bad--name/SKILL.md", ".agents/skills/foo/../bar/x",
		".agents/skills/foo/.git/config", `.agents/skills/foo/..\other`, ".claude/skills/foo/SKILL.md",
	} {
		var data bytes.Buffer
		if err := json.NewEncoder(&data).Encode(reviewEntry{Path: path, Before: []byte("old"), Mode: 0o600}); err != nil {
			t.Fatal(err)
		}
		data.WriteString(reviewChecksum(root, "review", data.Bytes()))
		if err := os.WriteFile(filepath.Join(home, "review"), data.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := New(root).PlanReviewRestore(NewUser(home), "review"); err == nil {
			t.Errorf("accepted unsafe archive path %q", path)
		}
	}
}
