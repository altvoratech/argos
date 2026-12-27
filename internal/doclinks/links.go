// Package doclinks resolves local document links against a supplied tree, never the disk.
package doclinks

import (
	"bytes"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// Index includes the directories implied by the files in the tree.
type Index map[string]bool

func New(paths []string) Index {
	exists := Index{".": true}
	for _, p := range paths {
		for ; !exists[p]; p = path.Dir(p) {
			exists[p] = true
		}
	}
	return exists
}

func (index Index) Resolve(name string) (string, bool) {
	for _, suffix := range []string{"", ".md", ".mdx"} {
		if index[name+suffix] {
			return name + suffix, true
		}
	}
	return name, false
}

const markdown = `(?m)\]\(\s*(?:<([^>\n]+)>|([^)\s]+))(?:\s+(?:"[^"\n]*"|'[^'\n]*'))?\s*\)|^[ \t]*\[[^\]\n]+\]:[ \t]*(\S+)`

var (
	fence  = regexp.MustCompile("(?ms)^[ \t]*(```+|~~~+).*?(?:^[ \t]*(?:```+|~~~+)[ \t]*$|\\z)")
	inline = regexp.MustCompile("`[^`\n]*`")
	hidden = regexp.MustCompile(`(?s)<!--.*?-->`)
	link   = regexp.MustCompile(markdown + `|\b(?:href|src)="([^"\n]+)"`)
	scheme = regexp.MustCompile(`^(?:[A-Za-z][A-Za-z0-9+.-]*:|//|#|/)`)

	// The inventory also reads HTML documents. Keep the staged check's syntax unchanged.
	htmlLink = regexp.MustCompile(markdown + `|(?i:\b(?:href|src)\s*=\s*(?:"([^"\n]+)"|'([^'\n]+)'))`)
	examples = regexp.MustCompile("(?ims)<(?:pre|code|script|style)\\b[^>]*>.*?</(?:pre|code|script|style)>|``+[^\\n]*?``+|^(?:    |\\t)[ \\t]*[^< \\t\\n][^\\n]*")
)

// mask preserves source locations and does not modify the caller's bytes.
func mask(text []byte, re *regexp.Regexp) []byte {
	if !re.Match(text) {
		return text
	}
	return re.ReplaceAllFunc(text, func(b []byte) []byte {
		return bytes.Map(func(r rune) rune {
			if r == '\n' {
				return r
			}
			return ' '
		}, b)
	})
}

// Prose skips examples and comments before the inventory reads headings and code spans.
func Prose(text []byte) []byte {
	if bytes.IndexByte(text, '\r') >= 0 {
		text = bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n"))
	}
	return mask(mask(mask(text, fence), hidden), examples)
}

// Links visits explicit local links in source order. For inventory, text must be
// the result of Prose. The staged check instead masks code before comments.
func (index Index) Links(file string, text []byte, inventory bool, visit func(target, name string, line int, missing bool)) {
	pattern := link
	if inventory {
		pattern = htmlLink
		text = mask(text, inline)
	} else {
		text = mask(mask(mask(text, fence), inline), hidden)
	}
	line, previous := 1, 0
	for _, m := range pattern.FindAllSubmatchIndex(text, -1) {
		target := ""
		for g := 2; g < len(m); g += 2 {
			if m[g] >= 0 {
				target = string(text[m[g]:m[g+1]])
				break
			}
		}
		name, _, _ := strings.Cut(target, "#")
		name, _, _ = strings.Cut(name, "?")
		if name == "" || scheme.MatchString(target) || strings.ContainsAny(name, "{}$") {
			continue
		}
		if decoded, err := url.PathUnescape(name); err == nil {
			name = decoded
		}
		if inventory && (scheme.MatchString(name) || strings.HasPrefix(name, "~") || strings.ContainsAny(name, "\\{}$")) {
			continue
		}
		name = path.Join(path.Dir(file), name)
		if strings.HasPrefix(name, "../") || name == ".." {
			continue
		}
		line += bytes.Count(text[previous:m[0]], []byte("\n"))
		previous = m[0]
		name, ok := index.Resolve(name)
		visit(target, name, line, !ok)
	}
}
