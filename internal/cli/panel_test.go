package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/altvoratech/argos/internal/lang"
)

func TestPanelShowsTheNextCommand(t *testing.T) {
	t.Chdir(t.TempDir())
	isolatedHome(t)
	next := func(want string) {
		t.Helper()
		out, err := output(t)
		if err != nil || !strings.Contains(out, "Next: "+want+"\n") {
			t.Errorf("want %q: %v\n%s", want, err, out)
		}
	}
	next("argos init --user")
	guided(t, "", "init", "--user")
	next("argos check")

	if out, err := exec.Command("git", "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	next("argos project setup")
	if err := os.WriteFile("argos.toml", []byte("version = 1\n[verify]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	next("argos project setup hooks")
	// A broken configuration is reported, and the panel still opens.
	if err := os.WriteFile("argos.toml", []byte("version = 1\nsenha = \"x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	next("argos project validate")
}

func TestMistakesSuggestACommand(t *testing.T) {
	t.Chdir(t.TempDir())
	isolatedHome(t)
	for line, want := range map[string]string{
		"init user":      "Did you mean: argos init --user",
		"doctor user":    "Did you mean: argos doctor --user",
		"chekc":          "Did you mean: argos check",
		"porject":        "Did you mean: argos project",
		"project stauts": "Did you mean: argos project status",
		"user updat":     "Did you mean: argos user update",
		"xyz":            "",
		"init banana":    "",
	} {
		_, err := output(t, strings.Fields(line)...)
		if err == nil || want != "" && !strings.HasSuffix(err.Error(), want) || want == "" && strings.Contains(err.Error(), "Did you mean") {
			t.Errorf("argos %s: %v", line, err)
		}
	}
}

// Both languages list the same commands, and what is not for people stays in English.
func TestPortugueseOutput(t *testing.T) {
	command := regexp.MustCompile(`(?m)^  ([a-z]+)\b`)
	names := func(text string) []string { return slices.Compact(command.FindAllString(text, -1)) }
	if a, b := names(usage), names(usagePortuguese); !slices.Equal(a, b) {
		t.Errorf("the help lists different commands:\n%q\n%q", a, b)
	}

	lang.Use(lang.Portuguese)
	t.Cleanup(func() { lang.Use(lang.English) })
	project(t, "version = 1\n[[disk]]\npath = \""+filepath.ToSlash(filepath.Join(t.TempDir(), "missing"))+"\"\n")
	if out, _ := output(t, "check"); !strings.Contains(out, "desconhecido") || !strings.Contains(out, "não deu para medir") {
		t.Errorf("check is not in Portuguese: %s", out)
	}
	if out, _ := output(t, "check", "--json"); !strings.Contains(out, `"level": "unknown"`) || !strings.Contains(out, "cannot measure") {
		t.Errorf("the JSON changed with the language: %s", out)
	}
}
