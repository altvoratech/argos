package cli

import (
	"os"
	"strings"
	"testing"
)

func TestVerifyRootLinksAndKeys(t *testing.T) {
	r := newRepo(t, `root=["*.md","argos.toml","docs/","messages/"]
links=true
[[verify.same_keys]]
name="messages"
files=["messages/*.json"]`)
	r.write("old.txt", "x")
	r.write("docs/guide.md", "[old problem](gone.md)")
	r.write("messages/en.json", `{"a":{"b":"x","c":"y"},"only":"x"}`)
	r.write("messages/pt.json", `{"a":{"b":"x","c":"y"}}`)
	r.git("commit", "-qm", "what was there before the rules")

	r.write("docs/guide.md", strings.Join([]string{
		"[old problem](gone.md)", "[ok](../README.md#part) [route](/pt/posts) [site](https://x.y/z) [part](#a) [folder](../messages)",
		"```", "[in code](nothing.md)", "```", "`[inline](nothing.md)`", "[no extension](other) ![image](a%20b.png)", "[ref]: ./lost.md",
	}, "\n"))
	r.write("docs/other.md", "")
	r.write("docs/a b.png", "")
	r.write("README.md", "")
	r.write("notes.txt", "")
	r.write("tmp/x", "")
	r.write("messages/pt.json", `{"a":{"b":"x"}}`)
	r.write("messages/en.json", `{"a":{"b":"x","c":"y"},"only":"x","new":[1]}`)
	r.expect(r.broken(), "root notes.txt", "root tmp/", "links docs/guide.md:8", "same_keys/messages messages/pt.json")
	out, _ := output(t, "verify", "same_keys")
	if !strings.Contains(out, "a.c (in messages/en.json), new (in messages/en.json)") || strings.Contains(out, "only") {
		t.Error("only the new differences matter: " + out)
	}
	r.expect(r.broken("--all"), "root notes.txt", "root old.txt", "root tmp/", "links docs/guide.md:1", "links docs/guide.md:8", "same_keys/messages messages/pt.json")
	r.git("reset", "-q", "--hard")

	// Removing the target breaks a document that the change does not touch.
	r.write("README.md", "[guide](docs/guide.md)")
	r.git("commit", "-qm", "x")
	r.git("rm", "-q", "docs/guide.md")
	r.expect(r.broken(), "links README.md:1")
	r.git("reset", "-q", "--hard")

	// A required document cannot leave, and tests do not ask for the changelog.
	r.write("argos.toml", `version=1
[verify]
required=["README.md","CHANGELOG.md"]
[[verify.together]]
name="changelog"
when=["src/**"]
except=["*_test.go"]
require=["CHANGELOG.md"]`)
	r.write("src/a_test.go", "")
	r.expect(r.broken(), "required CHANGELOG.md")
	r.write("src/a.go", "")
	r.expect(r.broken(), "together/changelog src/a.go", "required CHANGELOG.md")
	r.write("CHANGELOG.md", "")
	r.expect(r.broken())
	r.git("reset", "-q", "--hard")

	r.write("messages/pt.json", `{"a":`)
	r.expect(r.broken("same_keys"), "same_keys/messages messages/pt.json")
	r.git("rm", "-qf", "messages/pt.json")
	if _, err := output(t, "verify", "same_keys"); err == nil || !strings.Contains(err.Error(), "at least two") {
		t.Error("a rule that compares nothing must fail:", err)
	}
	r.git("reset", "-q", "--hard")
	r.write("notes.txt", "")
	os.WriteFile("m", []byte("x\n\nArgos-Allow: root - asked by the hosting service\n"), 0o600)
	r.expect(r.broken("--message", "m"))
}
