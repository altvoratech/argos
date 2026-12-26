package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
)

func project(t *testing.T, text string) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	if err := os.WriteFile(config.FileName, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func output(t *testing.T, args ...string) (string, error) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = write
	failed := Run(args)
	os.Stdout = stdout
	write.Close()
	text, _ := io.ReadAll(read)
	return string(text), failed
}

func TestTemplateIsValid(t *testing.T) {
	project(t, template)
	if out, err := output(t, "validate"); err != nil || !strings.Contains(out, "disk/root") {
		t.Fatalf("%q %v", out, err)
	}
	// Every commented block must be valid once uncommented.
	project(t, strings.ReplaceAll(strings.ReplaceAll(template, "# [[", "[["), "\n# ", "\n"))
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("ARGOS_WEBHOOK", "http://x")
	data, _ := os.ReadFile(config.FileName)
	lines := strings.Split(string(data), "\n")
	for i, line := range lines { // Prose lines have no assignment and no table.
		if line != "" && !strings.Contains(line, " = ") && !strings.HasPrefix(line, "[") {
			lines[i] = "#" + line
		}
	}
	os.WriteFile(config.FileName, []byte(strings.Join(lines, "\n")), 0o600)
	if out, err := output(t, "validate"); err != nil || !strings.Contains(out, "jobs/queue") {
		t.Fatalf("%q %v", out, err)
	}
}

func TestCronWarnsOncePerProblem(t *testing.T) {
	var healthy atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !healthy.Load() {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer target.Close()
	var alerts []string
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var a struct{ Event string }
		_ = json.NewDecoder(r.Body).Decode(&a)
		alerts = append(alerts, a.Event)
	}))
	defer hook.Close()
	t.Setenv("HOOK", hook.URL)
	project(t, "version=1\nname='app'\n[notify]\nwebhook_env='HOOK'\n[[http]]\nname='api'\nattempts=1\nurl='"+target.URL+"'")

	for range 3 {
		out, err := output(t, "check", "--notify", "--json")
		var status Status
		if !errors.As(err, &status) || check.Level(status).ExitCode() != 2 || !json.Valid([]byte(out)) {
			t.Fatalf("%q %v", out, err)
		}
	}
	healthy.Store(true)
	for range 2 {
		if _, err := output(t, "check", "--notify"); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(alerts, " "); got != "opened recovered" {
		t.Fatalf("alerts = %s", got)
	}
	if out, _ := output(t, "episodes"); !strings.Contains(out, "HTTP 502") {
		t.Errorf("episodes = %q", out)
	}
}

func TestPlainCheckLeavesNoTrace(t *testing.T) {
	project(t, "version=1\n[[disk]]\npath='/'\nused_warn=0.001\nused_crit=100")
	if _, err := output(t, "check"); err == nil {
		t.Fatal("a warning must change the exit code")
	}
	if _, err := os.Stat("state"); err == nil {
		t.Fatal("check wrote state without --notify")
	}
}
