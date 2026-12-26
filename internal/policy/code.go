package policy

import (
	"regexp"
	"strings"
)

var (
	// Calls that delete or run something else. Static hints, not an attempt to run the code.
	risky = regexp.MustCompile(`\b(unlink(Sync)?|rm(Sync)?|rmdir(Sync)?|rmtree|removedirs|execSync|execFile(Sync)?|spawn(Sync)?|Popen|check_(?:call|output)|popen)\s*\(|\bsubprocess\.\w+\(|(?:^|[^.\w])(?:exec|system)\(|(?:child_process|cp)\.exec\(|\bos\.(?:system|exec\w*|spawn\w*)\s*\(|\bos\.remove\(|\bBun\.\$|\bsh\s*(\(|` + "`" + `)|\b(?:unlink|system)\s+["']`)
	// Calls that write, with or without a path that can be seen.
	saves = regexp.MustCompile(`\bopen\s*\([^)\n]*["'][rwax]?b?[wax+]b?\+?["']|\bwriteFile(?:Sync)?\s*\(|\bappendFile(?:Sync)?\s*\(|\bcreateWriteStream\s*\(|\bBun\.write\s*\(|\.write_(?:text|bytes)\s*\(|\bshutil\.(?:copy\w*|move)\s*\(|\bos\.(?:rename|replace|makedirs|mkdir)\s*\(|\.mkdir\s*\(|\bmkdir(?:Sync)?\s*\(|\b(?:copyFile|rename|cp)(?:Sync)?\s*\(|\.touch\s*\(|\bFile\.write\s*\(|(?:^|[^.\w])write\(`)
	// The same calls with a literal path in front.
	savesTo = regexp.MustCompile(`\bopen\s*\(\s*(?:r|b)?(?:"([^"\n]+)"|'([^'\n]+)')\s*,\s*(?:mode\s*=\s*)?["'](?:[wax]|r\+|rb\+)|\b(?:writeFile(?:Sync)?|appendFile(?:Sync)?|createWriteStream|Bun\.write|mkdir(?:Sync)?|os\.makedirs|os\.mkdir|File\.write)\s*\(\s*(?:"([^"\n]+)"|'([^'\n]+)')|(?:^|[^.\w])write\(\s*(?:"([^"\n]+)"|'([^'\n]+)')\s*,|\bPath\s*\(\s*(?:"([^"\n]+)"|'([^'\n]+)')\s*\)\s*\.\s*(?:write_text|write_bytes|touch|mkdir|open\s*\(\s*["'][wax])|\b(?:copyFile|rename|cp)(?:Sync)?\s*\([^,\n]+,\s*(?:"([^"\n]+)"|'([^'\n]+)')|\bshutil\.(?:copy\w*|move)\s*\([^,\n]+,\s*(?:"([^"\n]+)"|'([^'\n]+)')|\bos\.(?:rename|replace)\s*\([^,\n]+,\s*(?:"([^"\n]+)"|'([^'\n]+)')`)
	literal = regexp.MustCompile("\"([^\"\\s]{2,300})\"|'([^'\\s]{2,300})'|`([^`\\s]{2,300})`")
)

func groups(m []string) string {
	for _, g := range m[1:] {
		if g != "" {
			return g
		}
	}
	return ""
}

// code looks for what a program names. A program can build a path in ways that no reading
// finds, so what writes without a visible path asks.
func (i *inspection) code(name, text, cwd string) error {
	for _, m := range literal.FindAllStringSubmatch(text, -1) {
		path := groups(m)
		if secretPath(path) && !strings.ContainsAny(path, "*{}()|<>") {
			i.add(Deny, "secret", "This file holds secrets, and what is read goes to the model.", path, path)
		}
	}
	writes := saves.MatchString(text)
	visible := false
	for _, m := range savesTo.FindAllStringSubmatch(text, -1) {
		path := groups(m)
		if path == "" || strings.Contains(path, "${") || cwd == "" {
			continue
		}
		visible = true
		if err := i.write(cwd, path); err != nil {
			return err
		}
	}
	if writes {
		// The path may be in a variable. Any text of the program that names a protected place
		// counts as its target.
		for _, m := range literal.FindAllStringSubmatch(text, -1) {
			path := groups(m)
			if !strings.Contains(path, "/") || strings.Contains(path, "://") || strings.ContainsAny(path, "*{}()|<>\\") || cwd == "" {
				continue
			}
			real, err := canonical(cwd, path)
			if err != nil {
				continue
			}
			if i.own(real, false) {
				return nil
			}
			root, err := gitRoot(real)
			if err != nil {
				return err
			}
			if err := i.create(real, root); err != nil {
				return err
			}
		}
	}
	switch {
	case risky.MatchString(text):
		i.indirect("The program deletes files or runs other commands, which Argos cannot verify.", name, cwd, text)
	case writes && !visible:
		i.indirect("The program writes to a path that Argos cannot see.", name, cwd, text)
	}
	return nil
}

// indirect asks about effects that cannot be seen, unless the project turned that off.
func (i *inspection) indirect(reason, detail string, key ...string) {
	i.maybeReadOnly(reason, detail)
	if root, err := gitRoot(i.Cwd); err == nil {
		if p := i.settings(root); p != nil && p.AllowScripts {
			return
		}
	}
	i.add(Ask, "indirect", reason, detail, append([]string{detail}, key...)...)
}
