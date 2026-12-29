package policy

import (
	"regexp"
	"strings"
)

var (
	// Calls that delete or run something else. Static hints, not an attempt to run the code.
	deletes = regexp.MustCompile(`\b(unlink(Sync)?|rm(Sync)?|rmdir(Sync)?|rmtree|removedirs)\s*\(|\bos\.remove\(|\bunlink\s+["']`)
	runs    = regexp.MustCompile(`\b(execSync|execFile(Sync)?|spawn(Sync)?|Popen|check_(?:call|output)|popen)\s*\(|\bsubprocess\.\w+\(|(?:^|[^.\w])(?:exec|system)\(|(?:child_process|cp)\.exec\(|\bos\.(?:system|exec\w*|spawn\w*)\s*\(|\bBun\.\$|\bsh\s*(\(|` + "`" + `)|\bsystem\s+["']`)
	// Calls that write, with or without a path that can be seen.
	saves = regexp.MustCompile(`\bopen\s*\([^)\n]*["'][rwax]?b?[wax+]b?\+?["']|\bwriteFile(?:Sync)?\s*\(|\bappendFile(?:Sync)?\s*\(|\bcreateWriteStream\s*\(|\bBun\.write\s*\(|\.write_(?:text|bytes)\s*\(|\bshutil\.(?:copy\w*|move)\s*\(|\bos\.(?:rename|replace|makedirs|mkdir)\s*\(|\.mkdir\s*\(|\bmkdir(?:Sync)?\s*\(|\b(?:copyFile|rename|cp)(?:Sync)?\s*\(|\.touch\s*\(|\bFile\.write\s*\(|(?:^|[^.\w])write\(`)
	// The same calls with a literal path in front.
	savesTo = regexp.MustCompile(`\bopen\s*\(\s*(?:r|b)?(?:"([^"\n]+)"|'([^'\n]+)')\s*,\s*(?:mode\s*=\s*)?["'](?:[wax]|r\+|rb\+)|\b(?:writeFile(?:Sync)?|appendFile(?:Sync)?|createWriteStream|Bun\.write|mkdir(?:Sync)?|os\.makedirs|os\.mkdir|File\.write)\s*\(\s*(?:"([^"\n]+)"|'([^'\n]+)')|(?:^|[^.\w])write\(\s*(?:"([^"\n]+)"|'([^'\n]+)')\s*,|\bPath\s*\(\s*(?:"([^"\n]+)"|'([^'\n]+)')\s*\)\s*\.\s*(?:write_text|write_bytes|touch|mkdir|open\s*\(\s*["'][wax])|\b(?:copyFile|rename|cp)(?:Sync)?\s*\([^,\n]+,\s*(?:"([^"\n]+)"|'([^'\n]+)')|\bshutil\.(?:copy\w*|move)\s*\([^,\n]+,\s*(?:"([^"\n]+)"|'([^'\n]+)')|\bos\.(?:rename|replace)\s*\([^,\n]+,\s*(?:"([^"\n]+)"|'([^'\n]+)')`)
	// Only the file arguments count, not text that merely resembles a path.
	readsFrom = regexp.MustCompile(`\b(?:readFile(?:Sync)?|createReadStream|Bun\.file|File\.read|copyFile(?:Sync)?|shutil\.copy\w*)\s*\(\s*(?:"([^"\n]+)"|'([^'\n]+)')|\bopen\s*\(\s*[rb]?(?:"([^"\n]+)"|'([^'\n]+)')\s*(?:\)|,\s*(?:encoding\s*=|(?:mode\s*=\s*)?["']r))|\bPath\s*\(\s*(?:"([^"\n]+)"|'([^'\n]+)')\s*\)\s*\.\s*(?:read_text|read_bytes|open\s*\(\s*(?:\)|["']r))`)
	changes   = regexp.MustCompile(`\b(?:unlink|rm|rmdir|rename)(?:Sync)?\s*\(\s*(?:"([^"\n]+)"|'([^'\n]+)')|\b(?:os\.(?:remove|replace|removedirs)|shutil\.(?:rmtree|move))\s*\(\s*(?:"([^"\n]+)"|'([^'\n]+)')|\bPath\s*\(\s*(?:"([^"\n]+)"|'([^'\n]+)')\s*\)\s*\.\s*(?:unlink|rename|replace|rmdir)`)
	literal   = regexp.MustCompile("\"([^\"\\s]{2,300})\"|'([^'\\s]{2,300})'|`([^`\\s]{2,300})`")
)

// Recognize whole programs, not substrings: a previous statement could
// rebind print, or a quoted example could itself be passed to an interpreter.
// Keep interpolation, escapes and expressions on the normal inspection path.
func outputLine(call, extra, comment string) *regexp.Regexp {
	value := `(?:"[^"\\]*"|'[^'\\]*'|[0-9]+` + extra + `)`
	args := value + `(?:[ \t]*,[ \t]*` + value + `)*`
	return regexp.MustCompile(`^(?:` + call + `[ \t]*\([ \t]*` + args + `[ \t]*\)[ \t]*;?[ \t]*)?(?:` + comment + `.*)?$`)
}

var (
	pythonOutput = outputLine("print", "", "#")
	jsOutput     = outputLine(`console\.log`, "|`[^`$\\\\]*`", "//")
)

func outputOnly(name, text string) bool {
	var python, js, ambiguous bool
	switch name {
	case "python", "python3":
		python = true
	case "node", "nodejs", "bun", "deno", "tsx":
		js = true
	case "eval", "codemode":
		python, js, ambiguous = true, true, true
	default:
		return false
	}
	// Unresolved shell expansions, source encodings and other line
	// terminators can change where the code starts or a comment ends.
	if strings.Contains(text, unknownExpansion) || strings.ContainsAny(text, "\r\u2028\u2029") ||
		python && (strings.Contains(text, "coding:") || strings.Contains(text, "coding=")) {
		return false
	}
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimLeft(line, " \t")
		// Without a language tag, a trailing // might be division.
		if ambiguous && !strings.HasPrefix(line, "//") && strings.Contains(line, "//") {
			js = false
		}
		python = python && pythonOutput.MatchString(line)
		js = js && jsOutput.MatchString(line)
		if !python && !js {
			return false
		}
	}
	return true
}

func groups(m []string) string {
	for _, g := range m[1:] {
		if g != "" {
			return g
		}
	}
	return ""
}

func (i *inspection) programInputs(text, cwd string) {
	for _, match := range readsFrom.FindAllStringSubmatch(text, -1) {
		i.named(cwd, groups(match), "read")
	}
	for _, match := range changes.FindAllStringSubmatch(text, -1) {
		i.named(cwd, groups(match), "delete")
	}
}

// code looks for what a program names. A program can build a path in ways that no reading
// finds, so what writes without a visible path asks.
func (i *inspection) code(name, text, cwd string) error {
	if outputOnly(name, text) {
		return nil
	}
	for _, m := range literal.FindAllStringSubmatch(text, -1) {
		path := groups(m)
		if secretPath(path) && !strings.ContainsAny(path, "*{}()|<>") {
			i.add(Deny, "secret", "This file holds secrets, and what is read goes to the model.", path, path)
		}
	}
	if i.rules.Project != nil {
		i.programInputs(text, cwd)
	}
	writes := saves.MatchString(text)
	visible := false
	for _, m := range savesTo.FindAllStringSubmatch(text, -1) {
		path := groups(m)
		if path == "" || strings.Contains(path, "${") || cwd == "" {
			continue
		}
		visible = true
		if err := i.write(cwd, path, nil); err != nil {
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
			root, err := GitRoot(real)
			if err != nil {
				return err
			}
			if !visible {
				i.access(cwd, path, real, root, "write", nil)
			}
			if err := i.create(real, root); err != nil {
				return err
			}
		}
	}
	var effects []string
	if deletes.MatchString(text) {
		effects = append(effects, "delete files")
	}
	if runs.MatchString(text) {
		effects = append(effects, "run other commands")
	}
	if writes && !visible {
		effects = append(effects, "write to an unknown path")
	}
	if len(effects) != 0 {
		i.indirect("This program may "+strings.Join(effects, " and ")+". Argos cannot verify all targets.", name, cwd, text)
	}
	return nil
}

// indirect asks about effects that cannot be seen, unless the project turned that off.
func (i *inspection) indirect(reason, detail string, key ...string) {
	i.maybeReadOnly(reason, detail)
	if root, err := GitRoot(i.Cwd); err == nil {
		if p := i.settings(root); p != nil && p.AllowScripts {
			return
		}
	}
	i.add(Ask, "indirect", reason, detail, append([]string{detail}, key...)...)
}
