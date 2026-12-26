package verify

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/glob"
	"github.com/altvoratech/argos/internal/repo"
)

// RestrictedRoot returns the name that would violate the root rule if
// introduced by a project integration. Never grant exceptions during setup.
func RestrictedRoot(allowed []string, file string) string {
	if len(allowed) != 0 {
		if found := root(allowed, nil, []string{file}); len(found) != 0 {
			return found[0].File
		}
	}
	return ""
}

// root looks at new names in the first level of the repository.
func root(allowed, before, after []string) []Finding {
	folders := slices.ContainsFunc(allowed, func(p string) bool { return strings.HasSuffix(p, "/") })
	top := func(file string) string {
		if folder, _, ok := strings.Cut(file, "/"); ok {
			return folder + "/"
		}
		return file
	}
	seen := map[string]bool{}
	for _, file := range before {
		seen[top(file)] = true
	}
	var found []Finding
	for _, file := range after {
		name := top(file)
		if seen[name] || strings.HasSuffix(name, "/") && !folders {
			continue
		}
		seen[name] = true
		if !slices.ContainsFunc(allowed, func(p string) bool { ok, _ := path.Match(p, name); return ok }) {
			found = append(found, Finding{Rule: "root", File: name,
				Message: "is not in the list of what the root of the project may have. Move it to a folder, or add it to verify.root"})
		}
	}
	return found
}

// required does not depend on the change: these files are an agreement of the project.
func required(files, after []string) []Finding {
	var found []Finding
	for _, file := range files {
		if !slices.Contains(after, file) {
			found = append(found, Finding{Rule: "required", File: file, Message: "must exist in the repository"})
		}
	}
	return found
}

// tree is one side of a change: its paths and, on demand, what some of them have.
type tree struct {
	rev   string
	none  bool
	paths []string
}

func (t tree) read(ctx context.Context, git repo.Git, want func(string) bool) (map[string][]byte, error) {
	if t.none {
		return nil, nil
	}
	return git.Read(ctx, t.rev, slices.DeleteFunc(slices.Clone(t.paths), func(p string) bool { return !want(p) }))
}

var (
	fence  = regexp.MustCompile("(?ms)^[ \t]*(```+|~~~+).*?(?:^[ \t]*(?:```+|~~~+)[ \t]*$|\\z)")
	inline = regexp.MustCompile("`[^`\n]*`")
	hidden = regexp.MustCompile(`(?s)<!--.*?-->`)
	link   = regexp.MustCompile(`(?m)\]\(\s*(?:<([^>\n]+)>|([^)\s]+))(?:\s+(?:"[^"\n]*"|'[^'\n]*'))?\s*\)|^[ \t]*\[[^\]\n]+\]:[ \t]*(\S+)|\b(?:href|src)="([^"\n]+)"`)
	scheme = regexp.MustCompile(`^(?:[A-Za-z][A-Za-z0-9+.-]*:|//|#|/)`)
)

// links has the local links without a target, as "file\x00target", and the line of each one. A
// link from the root, such as /docs, is a route of a site and is not checked.
func links(files map[string][]byte, paths []string) map[string]int {
	exists := map[string]bool{".": true}
	for _, p := range paths {
		for ; !exists[p]; p = path.Dir(p) {
			exists[p] = true
		}
	}
	blank := func(b []byte) []byte {
		return bytes.Map(func(r rune) rune {
			if r == '\n' {
				return r
			}
			return ' '
		}, b)
	}
	broken := map[string]int{}
	for file, text := range files {
		for _, re := range []*regexp.Regexp{fence, inline, hidden} {
			text = re.ReplaceAllFunc(text, blank)
		}
		for _, m := range link.FindAllSubmatchIndex(text, -1) {
			target := ""
			for g := 2; g < len(m); g += 2 {
				if m[g] >= 0 {
					target = string(text[m[g]:m[g+1]])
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
			name = path.Join(path.Dir(file), name)
			if strings.HasPrefix(name, "../") || name == ".." || exists[name] || exists[name+".md"] || exists[name+".mdx"] {
				continue
			}
			key := file + "\x00" + target
			if _, ok := broken[key]; !ok {
				broken[key] = bytes.Count(text[:m[0]], []byte("\n")) + 1
			}
		}
	}
	return broken
}

func brokenLinks(ctx context.Context, except glob.Set, git repo.Git, before, after tree) ([]Finding, error) {
	document := func(p string) bool {
		return (strings.HasSuffix(p, ".md") || strings.HasSuffix(p, ".mdx")) && !except.Match(p)
	}
	old, err := before.read(ctx, git, document)
	if err != nil {
		return nil, err
	}
	now, err := after.read(ctx, git, document)
	if err != nil {
		return nil, err
	}
	known, broken := links(old, before.paths), links(now, after.paths)
	var found []Finding
	for _, key := range sorted(broken) {
		if _, ok := known[key]; ok {
			continue
		}
		file, target, _ := strings.Cut(key, "\x00")
		found = append(found, Finding{Rule: "links", File: file, Line: broken[key], Message: "links to " + target + ", which is not in the repository"})
	}
	slices.SortStableFunc(found, func(a, b Finding) int { return cmp.Or(cmp.Compare(a.File, b.File), a.Line-b.Line) })
	return found, nil
}

func sameKeys(ctx context.Context, r config.SameKeys, git repo.Git, before, after tree) ([]Finding, error) {
	name := "same_keys/" + r.Name
	now, err := after.read(ctx, git, r.FileSet.Match)
	if err != nil {
		return nil, err
	}
	if len(now) < 2 {
		return nil, fmt.Errorf("%s: %d files match %s, and at least two are needed", name, len(now), strings.Join(r.Files, ", "))
	}
	old, err := before.read(ctx, git, r.FileSet.Match)
	if err != nil {
		return nil, err
	}
	known, _ := missing(old)
	lacks, invalid := missing(now)
	var found []Finding
	for _, file := range sorted(invalid) {
		found = append(found, Finding{Rule: name, File: file, Message: "is not a valid JSON object: " + invalid[file]})
	}
	for _, file := range sorted(lacks) {
		var fresh []string
		for _, key := range sorted(lacks[file]) {
			if _, ok := known[file][key]; !ok {
				fresh = append(fresh, key+" (in "+lacks[file][key]+")")
			}
		}
		if len(fresh) == 0 {
			continue
		}
		message := "lacks " + strings.Join(fresh[:min(len(fresh), 8)], ", ")
		if more := len(fresh) - 8; more > 0 {
			message += fmt.Sprintf(" and %d more", more)
		}
		found = append(found, Finding{Rule: name, File: file, Message: strings.TrimSpace(message + ". " + r.Message)})
	}
	return found, nil
}

// missing has, for each file, the keys that others have, with the name of one that has it.
func missing(files map[string][]byte) (lacks map[string]map[string]string, invalid map[string]string) {
	lacks, invalid = map[string]map[string]string{}, map[string]string{}
	keys, owner := map[string]map[string]bool{}, map[string]string{}
	for _, file := range sorted(files) {
		var object map[string]any
		if err := json.Unmarshal(files[file], &object); err != nil {
			invalid[file] = err.Error()
			continue
		}
		keys[file] = map[string]bool{}
		flatten("", object, func(key string) {
			keys[file][key] = true
			if owner[key] == "" {
				owner[key] = file
			}
		})
	}
	for file, has := range keys {
		lacks[file] = map[string]string{}
		for key, other := range owner {
			if !has[key] {
				lacks[file][key] = other
			}
		}
	}
	return lacks, invalid
}

// flatten names each text by its way from the top, as in "header.menu.open".
func flatten(prefix string, object map[string]any, add func(string)) {
	for key, value := range object {
		if inner, ok := value.(map[string]any); ok && len(inner) > 0 {
			flatten(prefix+key+".", inner, add)
			continue
		}
		add(prefix + key)
	}
}
