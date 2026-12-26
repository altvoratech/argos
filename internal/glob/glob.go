// Package glob matches the file patterns of argos.toml.
package glob

import (
	"fmt"
	"regexp"
	"strings"
)

// Set matches a path when any of its patterns does. An empty set matches nothing.
type Set []*regexp.Regexp

var routeFolder = regexp.MustCompile(`^\[{1,2}[\w.-]+\]{1,2}$`)

// foreign finds syntax of other tools, which would never match.
func foreign(p string) bool {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		if strings.ContainsAny(part, "[]{}!\\") && (i == len(parts)-1 || !routeFolder.MatchString(part)) {
			return true
		}
	}
	return false
}

// Compile reads patterns relative to the root of the repository. * and ? stay inside a
// folder and ** crosses them. A pattern without a slash matches the name in any folder. A
// folder such as [slug], of a Next.js route, is taken as it is.
func Compile(patterns []string) (Set, error) {
	set := make(Set, len(patterns))
	for i, p := range patterns {
		if p == "" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "./") || strings.HasSuffix(p, "/") || foreign(p) {
			return nil, fmt.Errorf("invalid pattern %q: use a path from the root of the repository with *, ** or ?, such as \"src/**/*.ts\"", p)
		}
		if !strings.Contains(p, "/") {
			p = "**/" + p
		}
		var re strings.Builder
		re.WriteString("^")
		for len(p) > 0 {
			switch {
			case strings.HasPrefix(p, "**/"):
				re.WriteString("(?:.*/)?")
				p = p[3:]
			case strings.HasPrefix(p, "**"):
				re.WriteString(".*")
				p = p[2:]
			case p[0] == '*':
				re.WriteString("[^/]*")
				p = p[1:]
			case p[0] == '?':
				re.WriteString("[^/]")
				p = p[1:]
			default:
				n := strings.IndexAny(p, "*?")
				if n < 0 {
					n = len(p)
				}
				re.WriteString(regexp.QuoteMeta(p[:n]))
				p = p[n:]
			}
		}
		compiled, err := regexp.Compile(re.String() + "$")
		if err != nil {
			return nil, err
		}
		set[i] = compiled
	}
	return set, nil
}

// Match reports whether any pattern matches the path.
func (s Set) Match(path string) bool {
	for _, re := range s {
		if re.MatchString(path) {
			return true
		}
	}
	return false
}

// Any reports whether any pattern matches any of the paths.
func (s Set) Any(paths []string) bool {
	for _, p := range paths {
		if s.Match(p) {
			return true
		}
	}
	return false
}
