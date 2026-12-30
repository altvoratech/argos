package skills

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/altvoratech/argos/internal/config"
)

const maxDocumentSize = 1 << 20

var directories = []string{".agents/skills", ".claude/skills"}

// Skill identifies a document, not everything installed alongside it.
type Skill struct {
	Name   string
	Path   string
	Digest string
}

// Digest accounts for editors converting line endings and tools omitting the
// last newline. Do not normalize spaces, indentation or any other content.
func Digest(data []byte) string {
	if bytes.Contains(data, []byte("\r\n")) {
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	}
	return fmt.Sprintf("%x", sha256.Sum256(bytes.TrimSuffix(data, []byte("\n"))))
}

// Document returns the name only for an exact project skill path.
func Document(rel string) string {
	for _, dir := range directories {
		name, ok := strings.CutPrefix(rel, dir+"/")
		if ok {
			if name, ok = strings.CutSuffix(name, "/SKILL.md"); ok && config.ValidSkillName(name) {
				return name
			}
		}
	}
	return ""
}

// Protect ancestors too: removing or replacing a directory changes the skill.
func Protect(rel, name string) bool {
	for _, dir := range directories {
		path := dir + "/" + name
		if rel == "." || rel == path || strings.HasPrefix(rel, path+"/") || strings.HasPrefix(path, rel+"/") {
			return true
		}
	}
	return false
}

// Find only inspects the requested skill. A project copy in .agents takes
// precedence over an agent-specific copy, including when it needs repair.
func Find(root, name string) (Skill, error) {
	if !config.ValidSkillName(name) {
		return Skill{}, errors.New("invalid skill name")
	}
	project, err := os.OpenRoot(root)
	if err != nil {
		return Skill{}, err
	}
	defer project.Close()
	return find(project, name)
}

func find(project *os.Root, name string) (Skill, error) {
	for _, dir := range directories {
		path, err := followJunction(project, dir+"/"+name)
		if err != nil {
			return Skill{}, err
		}
		path += "/SKILL.md"
		info, err := project.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return Skill{}, err
		}
		// Allow local mirrors between the two skill directories, but never
		// let an unrelated file provide instructions under another name.
		real, err := filepath.EvalSymlinks(filepath.Join(project.Name(), path))
		if err != nil {
			return Skill{}, err
		}
		root, err := filepath.EvalSymlinks(project.Name())
		if err != nil {
			return Skill{}, err
		}
		rel, err := filepath.Rel(root, real)
		if err != nil || Document(filepath.ToSlash(rel)) != name || !info.Mode().IsRegular() {
			return Skill{}, fmt.Errorf("%s: not a project skill file", path)
		}
		f, err := project.Open(path)
		if err != nil {
			return Skill{}, err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, maxDocumentSize+1))
		if err != nil {
			return Skill{}, err
		}
		if len(data) > maxDocumentSize {
			return Skill{}, fmt.Errorf("%s exceeds 1 MiB", path)
		}
		if !validDocument(data, name) {
			return Skill{}, fmt.Errorf("%s: expected YAML front matter with matching name and description, then instructions", path)
		}
		return Skill{Name: name, Path: path, Digest: Digest(data)}, nil
	}
	return Skill{}, fmt.Errorf("skill %s: %w", name, os.ErrNotExist)
}

// followJunction returns the folder that a Windows junction points to, relative to the
// project. os.Root refuses junctions, even those that stay inside, because their targets
// are absolute; it still refuses a target outside.
func followJunction(project *os.Root, folder string) (string, error) {
	info, err := project.Lstat(folder)
	if err != nil || info.Mode()&os.ModeIrregular == 0 {
		return folder, nil // Stat reports what is wrong.
	}
	target, err := os.Readlink(filepath.Join(project.Name(), folder))
	if err != nil {
		return folder, nil // Another kind of reparse point.
	}
	root, err := filepath.EvalSymlinks(project.Name())
	if err != nil {
		return "", err
	}
	// The target keeps the spelling used to create it, such as a short 8.3 name.
	if real, err := filepath.EvalSymlinks(target); err == nil {
		target = real
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return "", fmt.Errorf("%s: not a project skill folder", folder)
	}
	return filepath.ToSlash(rel), nil
}

func validDocument(data []byte, name string) bool {
	if bytes.Contains(data, []byte("\r\n")) {
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	}
	text, ok := bytes.CutPrefix(data, []byte("---\n"))
	if !ok {
		return false
	}
	header, body, ok := bytes.Cut(text, []byte("\n---\n"))
	var meta struct{ Name, Description string }
	return ok && len(bytes.TrimSpace(body)) > 0 && yaml.Unmarshal(header, &meta) == nil &&
		meta.Name == name && strings.TrimSpace(meta.Description) != ""
}

// List discovers local skills without executing scripts or following links
// outside the checkout. A mirrored skill appears just once.
func List(root string) ([]Skill, error) {
	project, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer project.Close()
	var result []Skill
	seen := map[string]bool{}
	for _, dir := range directories {
		folder, err := project.Open(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		entries, err := folder.ReadDir(-1)
		folder.Close()
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			name := entry.Name()
			// A Windows junction is irregular, not a symlink.
			if seen[name] || !config.ValidSkillName(name) || !entry.IsDir() && entry.Type()&(os.ModeSymlink|os.ModeIrregular) == 0 {
				continue
			}
			skill, err := find(project, name)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			seen[name] = true
			result = append(result, skill)
		}
	}
	slices.SortFunc(result, func(a, b Skill) int { return strings.Compare(a.Name, b.Name) })
	return result, nil
}
