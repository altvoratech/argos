package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func load(t *testing.T, text string) (*Config, error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), FileName)
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(file)
}

func TestLoadRejectsWhatWouldLeaveATargetUnwatched(t *testing.T) {
	for name, tc := range map[string]struct{ text, want string }{
		"typo in a limit":          {"version=1\n[[disk]]\npath='/'\nused_wran=70", "used_wran"},
		"password in the file":     {"version=1\n[[postgres]]\nurl='postgres://u:p@h/db'", "url_env"},
		"duration without unit":    {"version=1\n[[http]]\nurl='http://a'\ntimeout=5", "unit"},
		"negative duration":        {"version=1\n[[http]]\nurl='http://a'\ntimeout='-5s'", "invalid duration"},
		"size without unit":        {"version=1\n[[postgres]]\nurl_env='X'\nsize_limit='10'", "invalid size"},
		"repeated name":            {"version=1\n[[disk]]\npath='/'\n[[disk]]\npath='/home'", "repeated name"},
		"inverted limits":          {"version=1\n[[disk]]\npath='/'\nused_warn=99", "used_warn"},
		"inverted job limits":      {"version=1\n[[jobs]]\nurl_env='X'\ntable='t'\nstuck_warn='1h'\nstuck_crit='1m'", "warning limits"},
		"nothing to watch":         {"version=1", "nothing to do"},
		"address and variable":     {"version=1\n[[http]]\nurl='http://a'\nurl_env='X'", "url or url_env"},
		"address without a scheme": {"version=1\n[[http]]\nurl='localhost:3000'", "http://"},
		"future version":           {"version=2\n[[disk]]\npath='/'", "version must be 1"},
		"syntax error":             {"version=1\nname=!\n[[disk]]", "argos.toml:2:"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := load(t, tc.text); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestLoadFillsDefaults(t *testing.T) {
	c, err := load(t, "version=1\n[[jobs]]\nurl_env='X'\ntable='public.runs'\nstuck_warn='20m'\n[[postgres]]\nurl_env='X'\nsize_limit='10GB'\n[notify]\nrepeat='0s'")
	if err != nil {
		t.Fatal(err)
	}
	// The default critical limit follows the warning one, or it would end up below it.
	if got := c.Jobs[0].StuckCrit.Duration; got != 40*time.Minute {
		t.Errorf("stuck_crit = %s", got)
	}
	if c.Postgres[0].SizeLimit != 10_000_000_000 {
		t.Errorf("size_limit = %d", c.Postgres[0].SizeLimit)
	}
	if c.Notify.Repeat.Duration != 0 {
		t.Errorf("an explicit repeat of zero was replaced with %s", c.Notify.Repeat)
	}
}

func TestFindStopsAtTheRepository(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	outer := t.TempDir()
	repo := filepath.Join(outer, "repo")
	deep := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(filepath.Join(repo, ".git"), 0o755)
	os.WriteFile(filepath.Join(outer, FileName), nil, 0o600)
	if file, err := Find(deep); err == nil {
		t.Fatalf("used the file of another project: %s", file)
	}
	want := filepath.Join(repo, FileName)
	os.WriteFile(want, nil, 0o600)
	if file, err := Find(deep); err != nil || file != want {
		t.Fatalf("Find = %q, %v", file, err)
	}
}
