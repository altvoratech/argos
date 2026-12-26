package guard

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"
)

// ReadOnlyRule is the name under which a project is closed for changes.
const ReadOnlyRule = "read-only"

// Store keeps permissions and what each session was asked.
type Store struct{ Dir string }

// own has the files that agents cannot change.
func (s Store) own() []string {
	own := []string{s.Dir}
	if dir, err := os.UserConfigDir(); err == nil {
		own = append(own, filepath.Join(dir, "argos"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		own = append(own, filepath.Join(home, ".omp", "agent", "extensions", "argos.ts"), filepath.Join(home, ".claude", "settings.json"))
	}
	return own
}

func load[T any](file string) (value T, err error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return value, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &value)
	}
	if err != nil {
		return value, fmt.Errorf("%s: %w", file, err)
	}
	return value, nil
}

// save replaces the file at once: another process may be reading it.
func save(file string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(file), ".new-*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), file)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

func (s Store) permissions() string { return filepath.Join(s.Dir, "permissions.json") }

// Permissions lists the ones still valid.
func (s Store) Permissions() ([]Permission, error) {
	all, err := load[[]Permission](s.permissions())
	return slices.DeleteFunc(all, func(p Permission) bool { return !time.Now().Before(p.Until) }), err
}

// Set creates or replaces a permission. A date in the past removes it.
func (s Store) Set(p Permission) error {
	all, err := s.Permissions()
	if err != nil {
		return err
	}
	all = slices.DeleteFunc(all, func(o Permission) bool { return o.Project == p.Project && o.Rule == p.Rule })
	if time.Now().Before(p.Until) {
		all = append(all, p)
	}
	return save(s.permissions(), all)
}

func (s Store) allowed(project, rule string) (bool, error) {
	all, err := s.Permissions()
	return slices.ContainsFunc(all, func(p Permission) bool { return p.Project == project && p.Rule == rule }), err
}

// asked is what the last messages of a session say about changes.
type asked struct {
	ReadOnly bool `json:"read_only"`
	Stopped  bool `json:"stopped"`
}

var identifier = regexp.MustCompile(`^[\w.-]{1,120}$`)

func (s Store) session(id string) (string, error) {
	if !identifier.MatchString(id) || id[0] == '.' {
		return "", fmt.Errorf("invalid session %q", id)
	}
	return filepath.Join(s.Dir, "sessions", id+".json"), nil
}

var (
	// Orders for no changes at all. "Do not change the color" is about one thing only, and a
	// remark such as "the logo does not change" is not an order.
	handsOff = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:n[aã]o|never|do\s+not|don'?t|no)\s+(?:(?:execute|implemente|altere|mude|mexa|modifique|edite|escreva|toque|ejecutes|cambies|modifiques|implement|change|modify|edit|touch|write)(?:\s+em)?)(?:\s*(?:$|[.,;:!?\n–—-])|\s+(?:nada|nenhum\pL*|qualquer|mudan[cç]as?|altera[cç]\pL*|modifica[cç]\pL*|c[oó]digos?|(?:o|no|the)\s+(?:c[oó]di\pL*|projeto|code|project)|anything|any|ning[uú]n\pL*|cambios|changes?|code|ainda|agora|yet|now|mas|but|just|apenas|s[oó])(?:$|[^\pL]))|(?:^|[^\pL])(?:somente|s[oó]|apenas|modo)\s+leitura(?:$|[^\pL])|(?:^|[^\pL])read[- ]only\s+(?:mode|please)`)
	// Orders for changes, while the agent still works on the previous message.
	goAhead = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:pode|autorizo|autorizado|implement[ea]|execute|corrija|fa[cç]a|aplique|go ahead|do it|proceed)(?:$|[^\pL])`)
	pasted  = regexp.MustCompile("(?s)```.*?(?:```|$)|(?m:^[ \t]*[>│▏].*$)|<system-(?:reminder|notice)>.*?</system-(?:reminder|notice)>")
)

// prompt reads a message of the user. The order holds until a new message, but a remark sent
// while the agent works does not lift it.
func (s Store) prompt(id, text string) (bool, error) {
	file, err := s.session(id)
	if err != nil {
		return false, err
	}
	state, err := load[asked](file)
	if err != nil {
		return false, err
	}
	text = pasted.ReplaceAllString(text, "")
	switch {
	case handsOff.MatchString(text):
		state.ReadOnly = true
	case state.Stopped, goAhead.MatchString(text):
		state.ReadOnly = false
	}
	state.Stopped = false
	return state.ReadOnly, save(file, state)
}

func (s Store) stopped(id string) error {
	file, err := s.session(id)
	if err != nil {
		return err
	}
	state, err := load[asked](file)
	if err != nil {
		return err
	}
	if !state.ReadOnly {
		// Nothing to remember, so sessions do not pile up.
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	state.Stopped = true
	return save(file, state)
}

func (s Store) readOnly(id, dir string) (bool, error) {
	all, err := s.Permissions()
	if err != nil {
		return false, err
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	for _, p := range all {
		if rel, err := filepath.Rel(p.Project, dir); p.Rule == ReadOnlyRule && err == nil && filepath.IsLocal(rel) {
			return true, nil
		}
	}
	if id == "" {
		return false, nil
	}
	file, err := s.session(id)
	if err != nil {
		return false, err
	}
	state, err := load[asked](file)
	return state.ReadOnly, err
}
