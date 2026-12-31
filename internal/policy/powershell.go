package policy

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Shells of Windows that may receive a command. Empty is a POSIX shell.
const (
	PowerShell = "powershell"
	// AnyShell is for hosts that do not say which one they use: PowerShell, cmd or a POSIX shell.
	AnyShell = "any"
)

// What each parameter of a cmdlet receives.
const (
	isSwitch = iota
	isNumber
	isText
	isPath
)

type cmdlet struct {
	// content shows what files hold. The others show names and properties.
	content bool
	// filter only works on what comes from the pipe.
	filter     bool
	parameters map[string]int
	// positions has the parameters that take words without a name, in order.
	positions []string
}

var (
	childItem = &cmdlet{positions: []string{"path", "filter"}, parameters: map[string]int{
		"path": isPath, "literalpath": isPath, "filter": isText, "include": isText, "exclude": isText, "depth": isNumber,
		"recurse": isSwitch, "force": isSwitch, "file": isSwitch, "directory": isSwitch, "hidden": isSwitch, "name": isSwitch}}
	content = &cmdlet{content: true, positions: []string{"path"}, parameters: map[string]int{
		"path": isPath, "literalpath": isPath, "totalcount": isNumber, "head": isNumber, "first": isNumber,
		"tail": isNumber, "last": isNumber, "encoding": isText, "raw": isSwitch}}
	selectString = &cmdlet{content: true, positions: []string{"pattern", "path"}, parameters: map[string]int{
		"pattern": isText, "path": isPath, "literalpath": isPath, "context": isNumber, "encoding": isText,
		"simplematch": isSwitch, "casesensitive": isSwitch, "list": isSwitch, "quiet": isSwitch, "allmatches": isSwitch,
		"notmatch": isSwitch, "raw": isSwitch}}
	item = &cmdlet{positions: []string{"path"}, parameters: map[string]int{
		"path": isPath, "literalpath": isPath, "force": isSwitch}}
	testPath = &cmdlet{positions: []string{"path"}, parameters: map[string]int{
		"path": isPath, "literalpath": isPath, "pathtype": isText}}
	resolvePath  = &cmdlet{positions: []string{"path"}, parameters: map[string]int{"path": isPath, "literalpath": isPath}}
	location     = &cmdlet{}
	selectObject = &cmdlet{filter: true, positions: []string{"property"}, parameters: map[string]int{
		"property": isText, "expandproperty": isText, "first": isNumber, "last": isNumber, "skip": isNumber, "unique": isSwitch}}
	sortObject = &cmdlet{filter: true, positions: []string{"property"}, parameters: map[string]int{
		"property": isText, "descending": isSwitch, "unique": isSwitch}}
	measure = &cmdlet{filter: true, positions: []string{"property"}, parameters: map[string]int{
		"property": isText, "line": isSwitch, "word": isSwitch, "character": isSwitch, "sum": isSwitch, "average": isSwitch,
		"maximum": isSwitch, "minimum": isSwitch}}
	format = &cmdlet{filter: true, positions: []string{"property"}, parameters: map[string]int{
		"property": isText, "autosize": isSwitch, "wrap": isSwitch}}
	outString = &cmdlet{filter: true, parameters: map[string]int{"width": isNumber, "stream": isSwitch}}
)

// cmdlets has names that are harmless in PowerShell, cmd and a POSIX shell alike. That is why
// "sort", which writes files in the last two, and "type", which finds short names in cmd, are out.
var cmdlets = map[string]*cmdlet{
	"get-childitem": childItem, "gci": childItem, "ls": childItem, "dir": childItem,
	"get-content": content, "gc": content, "cat": content,
	"select-string": selectString, "sls": selectString,
	"get-item": item, "gi": item, "test-path": testPath, "resolve-path": resolvePath,
	"get-location": location, "pwd": location,
	"select-object": selectObject, "select": selectObject, "sort-object": sortObject,
	"measure-object": measure, "measure": measure,
	"format-table": format, "ft": format, "format-list": format, "fl": format, "out-string": outString,
}

var (
	listFlags = regexp.MustCompile(`^-[lahtrRS1]+$`)
	parameter = regexp.MustCompile(`^-[A-Za-z]+$`)
	number    = regexp.MustCompile(`^[0-9]+(?:,[0-9]+)?$`)
)

// element is one value of an argument. PowerShell joins them with commas.
type element struct {
	text   string
	quoted bool
}

type windowsRead struct {
	command
	content bool
	paths   []string
}

// ReadsOnly reports a command of a Windows shell that only reads, and that Argos understood
// entirely. Evaluate still has to check its files.
func ReadsOnly(source, shell string) bool {
	_, ok := windowsReads(source, shell)
	return ok
}

// windowsReads accepts a small part of the language: known cmdlets with literal arguments,
// joined by pipes, ";", "&&" or "||". Anything else is not understood, never guessed.
func windowsReads(source, shell string) ([]windowsRead, bool) {
	rest := strings.TrimSpace(source)
	var reads []windowsRead
	var args [][]element
	piped, text := false, false
	finish := func(pipe bool) bool {
		read, ok := bindCmdlet(args, piped, text)
		if !ok {
			return false
		}
		if !piped {
			text = read.content
		}
		reads, args, piped = append(reads, read), nil, pipe
		return true
	}
	for rest != "" {
		switch {
		case rest[0] == ' ' || rest[0] == '\t':
			rest = rest[1:]
		case strings.HasPrefix(rest, "&&"), strings.HasPrefix(rest, "||"):
			if !finish(false) {
				return nil, false
			}
			rest = rest[2:]
		case rest[0] == '|' || rest[0] == ';':
			if !finish(rest[0] == '|') {
				return nil, false
			}
			rest = rest[1:]
		default:
			arg, left, ok := argument(rest, shell)
			if !ok {
				return nil, false
			}
			args, rest = append(args, arg), left
		}
	}
	return reads, finish(false)
}

// argument takes the first word and the ones that commas add to it.
func argument(source, shell string) (arg []element, rest string, ok bool) {
	for {
		e, left, ok := value(source, shell)
		if !ok {
			return nil, "", false
		}
		arg = append(arg, e)
		if left == "" || strings.ContainsRune(" \t|;&", rune(left[0])) {
			return arg, left, true
		}
		if left[0] != ',' {
			return nil, "", false
		}
		source = strings.TrimLeft(left[1:], " \t")
	}
}

func value(source, shell string) (element, string, bool) {
	if source == "" {
		return element{}, "", false
	}
	quote := rune(source[0])
	if quote != '"' && quote != '\'' {
		end := strings.IndexFunc(source, func(r rune) bool { return !wordRune(r) && !strings.ContainsRune(`_./\:*?+=-`, r) })
		if end < 0 {
			end = len(source)
		}
		return element{text: source[:end]}, source[end:], end > 0
	}
	text, rest, ok := strings.Cut(source[1:], string(quote))
	// These have a meaning inside the quotes in at least one of the shells. Single quotes
	// protect nothing in cmd, and a final backslash hides the closing quote of a POSIX shell.
	special := "$`"
	if quote == '\'' {
		special = ""
	}
	if shell != PowerShell {
		special += "%"
		if quote == '\'' {
			special += `"|&<>^`
		}
	}
	if !ok || strings.ContainsAny(text, special) || strings.HasSuffix(text, `\`) ||
		strings.ContainsFunc(text, func(r rune) bool { return !wordRune(r) && (r < ' ' || r > '~') }) {
		return element{}, "", false
	}
	return element{text, true}, rest, true
}

// PowerShell also reads typographic quotes and dashes as syntax.
func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// bindCmdlet gives each argument to a parameter as PowerShell does: names first, and the
// remaining words to the positions still free.
func bindCmdlet(args [][]element, piped, text bool) (windowsRead, bool) {
	read := windowsRead{}
	if len(args) == 0 || len(args[0]) != 1 || args[0][0].quoted {
		return read, false
	}
	read.head = strings.ToLower(args[0][0].text)
	c := cmdlets[read.head]
	if c == nil || c.filter && !piped {
		return read, false
	}
	read.content = c.content
	bound := map[string]bool{}
	var free [][]element
	take := func(name string, values []element) bool {
		if bound[name] {
			return false
		}
		bound[name] = true
		for _, v := range values {
			switch c.parameters[name] {
			case isNumber:
				if !number.MatchString(v.text) {
					return false
				}
			case isPath:
				if !literalPath(v.text, c.content) {
					return false
				}
				read.paths = append(read.paths, v.text)
			}
		}
		return true
	}
	for n := 1; n < len(args); n++ {
		arg := args[n]
		for _, v := range arg {
			read.args = append(read.args, v.text)
		}
		if arg[0].quoted || !strings.HasPrefix(arg[0].text, "-") {
			free = append(free, arg)
			continue
		}
		word := arg[0].text
		if len(arg) != 1 || !parameter.MatchString(word) && !listFlags.MatchString(word) {
			return read, false
		}
		name := strings.ToLower(word[1:])
		kind, ok := c.parameters[name]
		switch {
		case !ok && read.head == "ls" && listFlags.MatchString(word):
		case !ok:
			return read, false
		case kind == isSwitch:
		default:
			n++
			if n == len(args) || !args[n][0].quoted && strings.HasPrefix(args[n][0].text, "-") || !take(name, args[n]) {
				return read, false
			}
			for _, v := range args[n] {
				read.args = append(read.args, v.text)
			}
		}
	}
	for _, name := range c.positions {
		if len(free) == 0 {
			break
		}
		if !bound[name] {
			if !take(name, free[0]) {
				return read, false
			}
			free = free[1:]
		}
	}
	if len(free) != 0 {
		return read, false
	}
	if piped {
		// A list of files into Select-String opens each one. Only text may go there.
		return read, c.filter || c == selectString && text && len(read.paths) == 0
	}
	return read, !c.content || len(read.paths) != 0
}

// literalPath accepts a path of a disk. It leaves out providers such as env: and HKLM:, shares
// of the network, streams, short names such as ENV~1 and endings that Windows ignores.
func literalPath(path string, content bool) bool {
	if path == "" || strings.HasPrefix(path, "-") {
		return false
	}
	rest := path
	if len(path) > 2 && path[1] == ':' && path[0]|0x20 >= 'a' && path[0]|0x20 <= 'z' && os.IsPathSeparator(path[2]) {
		rest = path[2:]
	}
	if strings.ContainsAny(rest, "~:[]{}<>|\"'`$%") || len(rest) > 1 && strings.ContainsRune(`/\`, rune(rest[0])) && strings.ContainsRune(`/\`, rune(rest[1])) {
		return false
	}
	parts := strings.FieldsFunc(rest, func(r rune) bool { return r == '/' || r == '\\' })
	for n, part := range parts {
		if part != "." && part != ".." && strings.TrimRight(part, ". ") != part {
			return false
		}
		if content && n < len(parts)-1 && strings.ContainsAny(part, "*?") {
			return false
		}
	}
	return true
}

// readWindows checks the files of a command that ReadsOnly accepts.
func (i *inspection) readWindows(reads []windowsRead) error {
	for _, read := range reads {
		read.cwd = i.Cwd
		if err := i.execution(read.command); err != nil {
			return err
		}
		if !read.content {
			continue // As with ls, names are not secrets.
		}
		for _, path := range read.paths {
			i.openWindows(path)
			// A POSIX shell drops the backslashes of a word.
			if plain := strings.ReplaceAll(path, `\`, ""); i.Shell == AnyShell && plain != path {
				if strings.Contains(plain, ":") {
					plain = plain[strings.LastIndex(plain, ":")+1:]
				}
				if plain != "" {
					i.openWindows(plain)
				}
			}
		}
	}
	return i.ctx.Err()
}

// openWindows checks a file, or each one that a pattern finds. Windows ignores the case.
func (i *inspection) openWindows(path string) {
	if !strings.ContainsAny(path, "*?") {
		i.named(i.Cwd, path, "read")
		return
	}
	split := strings.LastIndexAny(path, `/\`) + 1
	folder := path[:split]
	if folder == "" {
		folder = "."
	}
	dir, err := canonical(i.Cwd, folder)
	if err != nil {
		i.unknown("unverified")
		return
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		i.unknown("unverified")
		return
	}
	pattern := strings.ToLower(path[split:])
	for _, entry := range entries {
		if i.ctx.Err() != nil {
			return
		}
		if ok, err := filepath.Match(pattern, strings.ToLower(entry.Name())); err != nil {
			i.unknown("unverified")
			return
		} else if ok && !entry.IsDir() {
			i.named(i.Cwd, filepath.Join(dir, entry.Name()), "read")
		}
	}
}

// windowsCommand inspects the command of a Windows shell, and reports whether it was understood.
func (i *inspection) windowsCommand() (bool, error) {
	if !slices.Contains([]string{PowerShell, AnyShell}, i.Shell) {
		return false, nil
	}
	reads, ok := windowsReads(i.Command, i.Shell)
	if !ok {
		// Reading PowerShell as Bash would describe another command. The caller asks.
		return i.Shell == PowerShell, nil
	}
	return true, i.readWindows(reads)
}
