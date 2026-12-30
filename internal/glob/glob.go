// Package glob matches the file patterns of argos.toml.
package glob

import (
	"fmt"
	"io/fs"
	"path/filepath"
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
	return compile(patterns, false, false)
}

// CompileWithRoot also accepts ./ to anchor a name at the repository root.
// Patterns must use clean paths without parent directory components.
func CompileWithRoot(patterns []string) (Set, error) {
	return compile(patterns, true, false)
}

// CompileLocal matches agent targets using Windows case folding. Git tree
// rules still compare the original byte spelling on every platform.
func CompileLocal(patterns []string, allowRoot bool) (Set, error) {
	return compile(patterns, allowRoot, filepath.Separator == '\\')
}

func compile(patterns []string, allowRoot, fold bool) (Set, error) {
	set := make(Set, len(patterns))
	for i, p := range patterns {
		rooted := false
		if allowRoot {
			p, rooted = strings.CutPrefix(p, "./")
		}
		if p == "" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "./") || strings.HasSuffix(p, "/") ||
			allowRoot && (p == "." || !fs.ValidPath(p)) || foreign(p) {
			return nil, fmt.Errorf("invalid pattern %q: use a path from the root of the repository with *, ** or ?, such as \"src/**/*.ts\"", patterns[i])
		}
		if !rooted && !strings.Contains(p, "/") {
			p = "**/" + p
		}
		var re strings.Builder
		if fold {
			re.WriteString("(?i)")
		}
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
