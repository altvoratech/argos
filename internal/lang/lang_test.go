package lang

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func portugueseTest(t *testing.T) {
	t.Helper()
	Use(Portuguese)
	t.Cleanup(func() { Use(English) })
}

func TestTranslationsKeepTheirValues(t *testing.T) {
	for english, translated := range portuguese {
		if a, b := verbs(english), verbs(translated); !slices.Equal(a, b) {
			t.Errorf("%q has %v and its translation has %v", english, a, b)
		}
		if strings.TrimSpace(translated) == "" || strings.HasSuffix(english, "\n") {
			t.Errorf("%q: empty translation, or a key with a line break at the end", english)
		}
		// What the user copies must work in any language.
		for _, word := range strings.Fields(english) {
			if strings.HasPrefix(word, "--") && !strings.Contains(translated, strings.TrimRight(word, ".,;:")) {
				t.Errorf("%q lost the option %s", english, word)
			}
		}
	}
}

// A new message without a translation would show up in English in the middle of the others.
func TestMessagesOfTheProgramAreTranslated(t *testing.T) {
	portugueseTest(t)
	reason := map[string]int{"add": 2, "readOnly": 0, "maybeReadOnly": 0, "indirect": 0}
	found := 0
	for _, pattern := range []string{"../cli/*.go", "../guard/*.go", "../policy/*.go"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			set := token.NewFileSet()
			tree, err := parser.ParseFile(set, file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(tree, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				f, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				at, checked := reason[f.Sel.Name]
				owner, _ := f.X.(*ast.Ident)
				if owner != nil && owner.Name == "lang" && f.Sel.Name == "T" {
					at, checked = 0, true
				} else if !strings.Contains(file, "policy") {
					checked = false
				}
				if !checked || len(call.Args) <= at {
					return true
				}
				literal, ok := call.Args[at].(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					return true
				}
				text, err := strconv.Unquote(literal.Value)
				if err != nil {
					t.Fatal(err)
				}
				found++
				if _, exact := portuguese[strings.TrimRight(text, "\n")]; !exact && Text(text) == text {
					t.Errorf("%s: no translation for %q", set.Position(literal.Pos()), text)
				}
				return true
			})
		}
	}
	if found < 100 {
		t.Fatalf("found only %d messages: the test no longer reads the sources", found)
	}
}

func TestTextTranslatesFinishedMessages(t *testing.T) {
	portugueseTest(t)
	for message, want := range map[string]string{
		"C:/ is 67% full, 80 GB free":                              "C:/ está 67% cheio, com 80 GB livres",
		"/ is 91% full, 4.2 GB free; / has used 95% of its inodes": "/ está 91% cheio, com 4.2 GB livres; / usou 95% dos inodes",
		// The message of the project stays as its owner wrote it.
		"This action is forbidden by the project. Use the API. This deletes nothing.": "O projeto proíbe esta ação. Use the API. This deletes nothing.",
		"changed without README.pt-BR.md or docs/usage.md. Both say the same.":        "mudou sem README.pt-BR.md or docs/usage.md. Both say the same.",
		"The user asked for no changes. This writes to a file. Finish without it and say what you would do.": "O usuário pediu para não mudar nada. " +
			"Isto grava em um arquivo. Termine sem isso e diga o que você faria.",
		"This program may delete files and run other commands. Argos cannot verify all targets.": "Este programa pode apagar arquivos e rodar outros comandos. " +
			"O Argos não consegue conferir todos os alvos.",
		`The agent wants to write "docs/a. b.md". Project skill argos is missing or invalid. Approval covers only this action and does not count as a read.`: `O agente quer gravar "docs/a. b.md". ` +
			"A skill argos do projeto está faltando ou é inválida. A aprovação vale só para esta ação e não conta como leitura.",
		"deploy.sh:3 · rm $X · The path cannot be known in advance. Write it without variables or wildcards.": "deploy.sh:3 · rm $X · " +
			"Não dá para saber o caminho antes de rodar. Escreva sem variáveis nem curingas.",
		// Names that look like messages are not translated.
		"links to user, which is not in the repository": "aponta para user, que não está no repositório",
		`C:\repo\argos.toml: version must be 1`:         `C:\repo\argos.toml: version precisa ser 1`,
		"something nobody translated: 100% %s":          "something nobody translated: 100% %s",
		"":                                              "",
	} {
		if got := Text(message); got != want {
			t.Errorf("Text(%q)\n got %q\nwant %q", message, got, want)
		}
	}
	if long := strings.Repeat("a. ", maxText); Text(long) != long {
		t.Error("a message over the limit changed")
	}
}

func TestEnglishIsNotTouched(t *testing.T) {
	if T("Up to date") != "Up to date" || Text("This publishes commits.") != "This publishes commits." {
		t.Error("English was translated")
	}
}

func TestDetect(t *testing.T) {
	for forced, want := range map[string]string{
		"pt": Portuguese, "pt_BR.UTF-8": Portuguese, "PT-pt": Portuguese, "en": English, "ptx": English, "es": English, "C": English,
	} {
		t.Setenv("ARGOS_LANG", forced)
		if got := Detect(); got != want {
			t.Errorf("ARGOS_LANG=%s chose %s", forced, got)
		}
	}
}
