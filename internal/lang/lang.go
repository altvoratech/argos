// Package lang shows messages in the language of the user. The English text is the key, and
// a message without a translation stays in English.
package lang

import (
	"cmp"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
)

const (
	English    = "en"
	Portuguese = "pt"
)

// The program chooses once, at start. Tests and packages see English unless told otherwise.
var current = English

// Use changes the language of the messages.
func Use(language string) { current = language }

// Current is the language of the messages.
func Current() string { return current }

// Detect reads ARGOS_LANG and then the language of the system.
func Detect() string {
	if forced := os.Getenv("ARGOS_LANG"); forced != "" {
		return supported(forced)
	}
	return supported(system())
}

func supported(tag string) string {
	if language, _, _ := strings.Cut(strings.ReplaceAll(strings.ToLower(tag), "_", "-"), "-"); language == Portuguese || strings.HasPrefix(language, "pt.") {
		return Portuguese
	}
	return English
}

// T translates a fixed text or the format of a message, before its values are filled in.
func T(english string) string {
	if current != Portuguese {
		return english
	}
	text := strings.TrimRight(english, "\n")
	if translated, ok := portuguese[text]; ok {
		return translated + english[len(text):]
	}
	return english
}

// maxText bounds the work on one message. No message of Argos is close to it.
const maxText = 8 << 10

// Text translates a finished message for display. What decides, what is stored and what goes
// into JSON keeps the English text. Parts written by the project stay as they are.
func Text(message string) string {
	if current != Portuguese || len(message) > maxText {
		return message
	}
	lines := strings.Split(message, "\n")
	for n, line := range lines {
		text := strings.TrimLeft(line, " ")
		lines[n] = line[:len(line)-len(text)] + sentences(text)
	}
	return strings.Join(lines, "\n")
}

// sentences translates the longest known start and continues after it.
func sentences(text string) string {
	if translated, ok := whole(text); ok {
		return translated
	}
	for end := strings.LastIndex(text, ". "); end >= 0; end = strings.LastIndex(text[:end], ". ") {
		if translated, ok := whole(text[:end+1]); ok {
			return translated + " " + sentences(text[end+2:])
		}
	}
	if first, rest, ok := strings.Cut(text, ". "); ok {
		return first + ". " + sentences(rest)
	}
	return text
}

func whole(text string) (string, bool) {
	if translated, ok := portuguese[text]; ok {
		return translated, true
	}
	for _, p := range patterns() {
		if !strings.HasPrefix(text, p.prefix) {
			continue
		}
		values := p.expression().FindStringSubmatch(text)
		if values == nil {
			continue
		}
		values = values[1:]
		changed := p.english != p.translated
		for n, v := range p.verbs {
			// Only %v holds another message. Names and paths are never translated.
			if v == "%v" {
				inner := sentences(values[n])
				changed = changed || inner != values[n]
				values[n] = inner
			}
		}
		if !changed {
			continue
		}
		n := 0
		return verb.ReplaceAllStringFunc(p.translated, func(v string) string {
			if v == "%%" {
				return "%"
			}
			n++
			return values[n-1]
		}), true
	}
	return "", false
}

type pattern struct {
	english, translated, prefix string
	verbs                       []string
	literal                     int
	expression                  func() *regexp.Regexp
}

var verb = regexp.MustCompile(`%[-+0-9.]*[a-z]|%%`)

func verbs(format string) []string {
	return slices.DeleteFunc(verb.FindAllString(format, -1), func(v string) bool { return v == "%%" })
}

// The most specific format comes first, so that the result does not depend on the map.
var patterns = sync.OnceValue(func() []pattern {
	var list []pattern
	for english, translated := range portuguese {
		found := verbs(english)
		if len(found) == 0 {
			continue
		}
		prefix, _, _ := strings.Cut(english, "%")
		list = append(list, pattern{english, translated, prefix, found, len(verb.ReplaceAllString(english, "")),
			sync.OnceValue(func() *regexp.Regexp { return expression(english) })})
	}
	slices.SortFunc(list, func(a, b pattern) int {
		return cmp.Or(cmp.Compare(b.literal, a.literal), cmp.Compare(a.english, b.english))
	})
	return list
})

func expression(format string) *regexp.Regexp {
	var out strings.Builder
	out.WriteString(`^`)
	last := 0
	for _, at := range verb.FindAllStringIndex(format, -1) {
		out.WriteString(regexp.QuoteMeta(format[last:at[0]]))
		last = at[1]
		switch v := format[at[0]:at[1]]; v[len(v)-1] {
		case '%':
			out.WriteString(`%`)
		case 'd':
			out.WriteString(`(-?[0-9]+)`)
		case 'f':
			out.WriteString(`(-?[0-9]+(?:\.[0-9]+)?)`)
		case 'q':
			out.WriteString(`("(?:[^"\\]|\\.)*")`)
		case 'v':
			out.WriteString(`(.+?)`)
		default:
			// A name never swallows the next sentence or problem.
			out.WriteString(`((?:[^.;]|[.;][^ ])+?)`)
		}
	}
	out.WriteString(regexp.QuoteMeta(format[last:]) + `$`)
	return regexp.MustCompile(out.String())
}
