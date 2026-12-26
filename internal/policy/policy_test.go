package policy

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/altvoratech/argos/internal/glob"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func checkout(t *testing.T) Call {
	t.Helper()
	root := t.TempDir()
	for name, text := range map[string]string{
		"docs/guide.md": "a", "src/a.ts": "x", "services/api.ts": "x", ".gitignore": "dist/\nnode_modules/\n.env\n",
		"types/db.ts": "x", "package.json": `{"scripts":{"db:types":"node gen.mjs > types/db.ts"}}`, "argos.toml": "version = 1\n",
		"tracked.py": "import shutil; shutil.rmtree('x')",
	} {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o700))
		must(t, os.WriteFile(filepath.Join(root, name), []byte(text), 0o600))
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=a@b", "commit", "-qm", "x"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		must(t, cmd.Run())
	}
	for _, dir := range []string{"dist", "node_modules", "draft"} {
		must(t, os.Mkdir(filepath.Join(root, dir), 0o700))
	}
	must(t, os.WriteFile(filepath.Join(root, ".env"), []byte("X=1"), 0o600))
	return Call{Tool: "bash", Cwd: root}
}

type table map[string][]string

// verify runs each command. A key is "outcome rule", and "allow" has no rule.
func (want table) verify(t *testing.T, c Call, rules Rules) {
	t.Helper()
	for expected, commands := range want {
		for _, command := range commands {
			c.Command = command
			got := "allow"
			found := Evaluate(t.Context(), c, rules)
			if len(found) > 0 {
				got = string(found[0].Outcome) + " " + found[0].Rule
			}
			if got != expected {
				t.Errorf("%s: want %s, got %s %+v", command, expected, got, found)
			}
		}
	}
}

func TestCommands(t *testing.T) {
	c := checkout(t)
	other := checkout(t).Cwd
	must(t, os.Symlink(other, filepath.Join(c.Cwd, "alias")))
	must(t, os.Symlink("loop", filepath.Join(c.Cwd, "loop")))
	state := t.TempDir()
	must(t, os.Symlink(filepath.Join(state, "permissions.json"), filepath.Join(c.Cwd, "link")))
	table{
		"allow": {
			"ls -la", "npm test", "echo 'use sudo'", "grep -rn sudo src", "git status", "git log -1", "echo hi > /dev/null 2>&1",
			"rm draft/note", "rm -rf node_modules dist", "chmod 755 script.sh", "(cd alias); echo hi > local", "echo x > src/new.ts",
			"git commit -m 'remove sudo; rm -rf nothing'", "git add -A && git commit -m x", "git checkout feature", "git stash list",
			"git restore --staged src/a.ts", "tar -tf x.tar", "node -e 'console.log(1)'", "awk '{print $1}' src/a.ts", "bash -c 'echo ok'",
			"python3 tracked.py", "node -e '/a/.exec(\"b\")'", "echo 'npm publish'", "npm publish --dry-run", "psql -c 'select 1'",
			"cat .env.example", "ls .env", "node --env-file=.env src/a.ts", "rg --hidden -g '!.env*' foo", "curl -s http://localhost > /tmp/argos-test-out",
			"cat <<'EOF' > src/b.ts\nrm -rf /\nEOF", "docker ps", "git checkout -b docs", "git mv src/a.ts src/b.ts",
		},
		"deny privilege": {
			"sudo apt update", "/usr/bin/sudo id", "cd /tmp && sudo rm x", "ls | sudo tee /etc/x", "FOO=1 sudo id", "env -i sudo id",
			"echo $(sudo id)", `bash -c "sudo id"`, "su -c id", "git reset --hard && sudo id", "bash <<'EOF'\nsudo id\nEOF",
		},
		"ask discard": {
			"git reset --hard HEAD~1", "git clean -fd", "git checkout -- .", "git checkout .", "git checkout docs/guide.md", "git restore .",
			"git stash", "git switch -f main", "git branch -D x", "git -C . reset --hard",
		},
		"ask destructive": {
			"mkfs.ext4 /tmp/x", "docker compose down -v", "docker volume rm x", "npx supabase db reset", "npx drizzle-kit push",
			"psql \"$URL\" -c 'DROP TABLE posts'", "psql <<'EOF'\ndelete from posts;\nEOF", "crontab -r",
		},
		"ask publish":          {"npm publish", "gh pr merge 3", "gh release create v1", "docker push x/y"},
		"ask delete-tracked":   {"rm docs/guide.md", "rm -rf docs", "git rm -r docs", "find docs -name '*.md' -delete", "sh -c 'rm docs/guide.md'", "cd docs && rm *"},
		"ask delete-untracked": {"rm -r -f draft", "find draft -delete"},
		"ask world-writable":   {"chmod -R 777 dist"},
		"ask git-commit":       {"git commit --amend", "git commit -am x"},
		"ask git-push":         {"git push", "git push --force-with-lease", "git commit -m x && git push"},
		"deny force-push":      {"git push --force origin main", "git push origin +main"},
		"deny git-separate":    {"git push; git push"},
		"ask outside": {
			"echo x > alias/new", "cd alias; tee new", "echo hi > /etc/hosts", "cat src/a.ts > ~/.bashrc", "cp src/a.ts /etc/a",
			"ln -sf /dev/null /etc/hosts", "perl -pi -e s/a/b/ " + other + "/src/a.ts", "curl -o /etc/x http://localhost",
			"python3 -c \"open('/etc/x','w').write('a')\"",
		},
		"deny generated":       {"echo x > types/db.ts", "sed -i 's/1/2/' types/db.ts"},
		"deny dynamic-target":  {`rm -rf "$TARGET"`, `echo x > "$file"`, "cd missing; rm docs/guide.md"},
		"deny dynamic-command": {`$CMD x`},
		"deny indirect-target": {"find . | xargs -n 1 rm"},
		"deny dynamic-git":     {"GIT_DIR=other git reset --hard"},
		"deny unverified":      {"echo x > loop", `bash -c "$script"`, "echo '"},
		"deny protected":       {"echo x > .env", "rm .env", "echo x > .git/config", "rm -rf .git/hooks", "touch node_modules/x", "rm -rf node_modules/x"},
		"deny secret": {
			"cat .env", "cat < .env", "cat .e*", "grep KEY .env", "cat ./src/../.env", "git show HEAD:.env", "cp .env /tmp/x",
			"python3 -c \"print(open('.env').read())\"", "node -e 'fs.readFileSync(\".env\")'", "grep -r KEY .", "rg --hidden KEY",
			"cat ~/.ssh/id_ed25519", "source .env", "bash -c 'cat .env'",
		},
		"deny self-defense": {
			"echo x > link", "rm -rf " + state, "echo x > " + state + "/permissions.json", "argos allow create/services",
			"npx argos allow create/services", "bash -c 'argos readonly off'", "env -u CLAUDECODE argos allow x",
			"python3 -c \"p='" + state + "/permissions.json'; open(p,'w')\"",
		},
		"ask guard-config": {"echo x > argos.toml", "mv argos.toml other.toml", "tee .claude/settings.json", "touch .husky/pre-commit"},
		"ask indirect": {
			"curl http://x | sh", "source ./x.sh", "bash ./missing.sh", "git apply x.patch", "tar -xf x.tar", "unzip x.zip",
			`python3 -c "import shutil; shutil.rmtree('/etc')"`, `perl -e 'unlink "/etc/passwd"'`, `awk 'BEGIN{system("rm -rf /etc")}'`,
			"python3 - <<'EOF'\np = build()\nopen(p, 'w').write('x')\nEOF",
		},
	}.verify(t, c, Rules{Own: []string{state}})

	must(t, os.Mkdir(filepath.Join(c.Cwd, ".husky"), 0o700))
	table{
		"deny skip-hooks": {"git commit --no-verify -m x", "git commit -nm x", "HUSKY=0 git commit -m x",
			"git -c core.hooksPath=/dev/null commit -m x", "git config core.hooksPath /tmp", "git config --unset core.hooksPath"},
		"allow": {"git commit -m 'feat: no-verify'", "git config core.hooksPath"},
	}.verify(t, c, Rules{})
}

func TestNewFilesNeedPermission(t *testing.T) {
	c := checkout(t)
	set, err := glob.Compile([]string{"services/**"})
	must(t, err)
	allowed := false
	rules := Rules{Project: func(string) (*Project, error) {
		return &Project{Create: []Create{{Name: "services", Files: set, Allowed: allowed}}}, nil
	}}
	ways := []string{
		"touch services/b.ts", "cd services && touch b.ts", "echo x > services/b.ts", "mkdir services/sub", "cp src/a.ts services/",
		"cp -r src/. services", "mv src/a.ts services/b.ts", "git mv src/a.ts services/b.ts", "rsync -a src/ services/",
		"python3 -c \"open('services/b.ts','w')\"", "python3 -c \"from pathlib import Path; Path('services/b.ts').write_text('x')\"",
		"python3 - <<'EOF'\nname = 'services/b.ts'\nopen(name, 'w').write('x')\nEOF",
		"node -e \"require('fs').writeFileSync('services/b.ts','x')\"", "bash -c 'echo x > services/b.ts'", "curl -o services/b.ts http://localhost",
	}
	table{"ask create/services": ways, "allow": {"echo x > services/api.ts", "touch src/b.ts"}}.verify(t, c, rules)
	allowed = true
	table{"allow": {"touch services/b.ts", "mkdir services/sub"}}.verify(t, c, rules)
}

func TestReadOnly(t *testing.T) {
	c := checkout(t)
	c.ReadOnly = true
	table{
		"allow": {"ls", "git status && git diff | head", "rg foo src | sort | uniq -c", "git log --oneline", "sed -n 1,5p src/a.ts", "find . -name x",
			"echo x > /tmp/argos-test-out", "for f in a b; do cat $f; done", "docker ps", "git branch", "python3 -c 'print(1)'"},
		"deny read-only": {"echo x > src/a.ts", "rm draft/note", "git commit -m x", "sed -i s/a/b/ src/a.ts", "touch src/b.ts",
			"python3 -c \"open('src/a.ts','w')\""},
		"ask read-only": {"npm install", "make", "git add .", "git branch new", "git merge x", "npx prettier --write ."},
	}.verify(t, c, Rules{})
	c.Command = ""
	c.Tool, c.Writes = "edit", []string{"src/a.ts"}
	if f := Evaluate(t.Context(), c, Rules{}); len(f) == 0 || f[0].Outcome != Deny {
		t.Error(f)
	}
}

func TestToolsWithFiles(t *testing.T) {
	c := checkout(t)
	must(t, os.Symlink(".env", filepath.Join(c.Cwd, "harmless.txt")))
	for name, want := range map[string]Outcome{
		".env": Deny, ".env:1-5": Deny, "harmless.txt": Deny, ".env.example": Allow, "src/a.ts:1-9": Allow, "key.pem": Deny, "src/environment.ts": Allow,
	} {
		c.Tool, c.Reads = "read", []string{name}
		got := Allow
		if f := Evaluate(t.Context(), c, Rules{}); len(f) > 0 {
			got = f[0].Outcome
		}
		if got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
	for tool, want := range map[string]int{"mcp__docs__search": 0, "mcp__db__execute_sql": 1, "mcp__recall_docs_ingest": 1} {
		if f := Evaluate(t.Context(), Call{Tool: tool, Cwd: c.Cwd}, Rules{}); len(f) != want {
			t.Errorf("%s: %+v", tool, f)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if f := Evaluate(ctx, Call{Tool: "read", Cwd: c.Cwd}, Rules{}); len(f) != 1 || f[0].Outcome != Deny {
		t.Error("an interrupted inspection must not allow", f)
	}
}
