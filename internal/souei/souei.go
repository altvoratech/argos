// Package souei reads the structure of a project from the maps of Souei, a separate program:
// https://github.com/altvoratech/souei
package souei

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Map is what a scan found. Paths are relative to the root of the project.
type Map struct {
	Files map[string]*File
	// Styles is only filled on request.
	Styles []Rule
}

// File is one file and its connections.
type File struct {
	Role       string   `json:"role"`
	Imports    []string `json:"importsInternal"`
	Unresolved []string `json:"importsUnresolved"`
	UsedBy     []string `json:"importedBy"`
	Orphan     bool     `json:"orphan"`
	// Types has the Imports that only bring TypeScript types, which do not exist when the
	// program runs.
	Types []string `json:"-"`
}

// Rule is one rule of a stylesheet. Context has the blocks around it, such as @media.
type Rule struct {
	File     string
	Line     int
	Context  []string
	Selector string
	Rules    map[string]string
}

// ErrMissing explains how to install the program.
var ErrMissing = errors.New("Souei was not found, and the rules about the structure need it. Run: npm install --save-dev @altvoratech/souei")

// Find prefers the version that the project chose.
func Find(root string) (string, error) {
	local := filepath.Join(root, "node_modules", ".bin", "souei")
	if info, err := os.Stat(local); err == nil && !info.IsDir() {
		return local, nil
	}
	if file, err := exec.LookPath("souei"); err == nil {
		return file, nil
	}
	return "", ErrMissing
}

// Scan maps dir without writing to it.
func Scan(ctx context.Context, program, dir string, styles bool) (*Map, error) {
	out, err := os.MkdirTemp("", "argos-map-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(out)
	if err := run(ctx, program, out, "scan", "--no-history", "--out", out, dir); err != nil {
		return nil, err
	}
	var saved struct {
		Meta  struct{ Version int }
		Files map[string]*File
	}
	if err := read(filepath.Join(out, "project-map.json"), &saved); err != nil {
		return nil, err
	}
	if saved.Meta.Version != 1 || saved.Files == nil {
		return nil, errors.New("this version of Souei writes a map that Argos does not know. Update Argos")
	}
	m := &Map{Files: saved.Files}
	for name, file := range m.Files {
		if len(file.Imports) > 0 && slices.Contains([]string{".ts", ".tsx", ".mts", ".cts"}, path.Ext(name)) {
			b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
			if err != nil {
				return nil, err
			}
			file.Types = typeOnly(string(b), file.Imports)
		}
	}
	if styles {
		if err := run(ctx, program, out, "ui", "scan", dir, "--out", out); err != nil {
			return nil, err
		}
		if err := read(filepath.Join(out, "ui", "styles.json"), &m.Styles); err != nil {
			return nil, err
		}
	}
	return m, nil
}

var fromClause = regexp.MustCompile(`(?m)^[ \t]*(?:import|export)[ \t]+(type[ \t]+[\w*{])?[^;'"]*?from[ \t]*['"]([^'"]+)['"]`)

// typeOnly finds the imports that every declaration marks with "type". Souei has the files
// but not the declarations, so they are paired by name. In doubt, the import counts.
func typeOnly(text string, imports []string) []string {
	declarations := fromClause.FindAllStringSubmatch(text, -1)
	var types []string
	for _, target := range imports {
		only := false
		for _, d := range declarations {
			if stem(d[2]) != stem(target) {
				continue
			}
			if only = d[1] != ""; !only {
				break
			}
		}
		if only {
			types = append(types, target)
		}
	}
	return types
}

func stem(name string) string {
	name = strings.TrimSuffix(name, path.Ext(name))
	if path.Base(name) == "index" {
		name = path.Dir(name)
	}
	return path.Base(name)
}

func run(ctx context.Context, program, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	// The variables of a Git hook point to the repository, and dir is a copy of it.
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "GIT_") }), "NO_COLOR=1")
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("souei %s: %w: %s", args[0], err, strings.TrimSpace(output.String()))
	}
	return nil
}

func read(file string, value any) error {
	b, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(b, value)
	}
	if err != nil {
		return fmt.Errorf("map of Souei: %w", err)
	}
	return nil
}

// Path is a shortest way from one file to another that goal accepts, or nil. It follows what
// runs, without imports of types, and does not go through files that wall accepts.
func (m *Map) Path(from string, goal, wall func(string) bool) []string {
	return m.path(from, false, false, goal, wall)
}

// Connection also follows types, because they break too when the other side changes. With
// back, it goes from a file to who imports it.
func (m *Map) Connection(from string, back bool, goal func(string) bool) []string {
	return m.path(from, back, true, goal, func(string) bool { return false })
}

func (m *Map) path(from string, back, types bool, goal, wall func(string) bool) []string {
	previous := map[string]string{from: ""}
	for queue := []string{from}; len(queue) > 0; queue = queue[1:] {
		name := queue[0]
		if name != from && goal(name) {
			var steps []string
			for ; name != ""; name = previous[name] {
				steps = append(steps, name)
			}
			slices.Reverse(steps)
			return steps
		}
		file := m.Files[name]
		if file == nil || name != from && wall(name) {
			continue
		}
		next := file.Imports
		if back {
			next = file.UsedBy
		}
		for _, n := range next {
			if !types && slices.Contains(file.Types, n) {
				continue
			}
			if _, seen := previous[n]; !seen {
				previous[n] = name
				queue = append(queue, n)
			}
		}
	}
	return nil
}

// Reach has every file that a path from start touches, without start.
func (m *Map) Reach(start string, back bool) map[string]bool {
	seen := map[string]bool{}
	m.Connection(start, back, func(name string) bool { seen[name] = true; return false })
	return seen
}
