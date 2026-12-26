package episode

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	openFile    = "open.json"
	historyFile = "history.jsonl"
	keep        = 500
)

// Store keeps the episodes of a project in a folder.
type Store struct {
	dir  string
	lock *os.File
}

// Open takes the folder for this process. Two watchers of the same project would send
// everything twice.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := exclusive(lock); err != nil {
		lock.Close()
		return nil, fmt.Errorf("another argos is already watching this project (%s)", dir)
	}
	return &Store{dir, lock}, nil
}

// Close releases the folder.
func (s *Store) Close() error { return s.lock.Close() }

// Load reads the open episodes and the history.
func (s *Store) Load() (map[string]*Episode, []Episode, error) {
	open, err := Current(s.dir)
	if errors.Is(err, errDamaged) {
		// A watcher that refuses to start is worse than one that repeats an alert.
		file := filepath.Join(s.dir, openFile)
		if err := os.Rename(file, file+".damaged"); err != nil {
			return nil, nil, err
		}
		open = map[string]*Episode{}
	} else if err != nil {
		return nil, nil, err
	}
	past, err := History(s.dir)
	if err != nil {
		return nil, nil, err
	}
	if len(past) > keep {
		past = past[len(past)-keep:]
		if err := s.rewrite(past); err != nil {
			return nil, nil, err
		}
	}
	return open, past, nil
}

var errDamaged = errors.New("the saved state is damaged")

// Current reads the episodes that are still open.
func Current(dir string) (map[string]*Episode, error) {
	open := map[string]*Episode{}
	data, err := os.ReadFile(filepath.Join(dir, openFile))
	if errors.Is(err, fs.ErrNotExist) {
		return open, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(data, &open) != nil {
		return nil, errDamaged
	}
	return open, nil
}

// History reads the finished episodes, oldest first. Lines cut short by a full disk or a
// crash are skipped.
func History(dir string) ([]Episode, error) {
	f, err := os.Open(filepath.Join(dir, historyFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var past []Episode
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var e Episode
		if json.Unmarshal(lines.Bytes(), &e) == nil && e.Ended != nil {
			past = append(past, e)
		}
	}
	return past, lines.Err()
}

// SaveOpen replaces the open episodes in one step: a full disk keeps the previous file.
func (s *Store) SaveOpen(open map[string]*Episode) error {
	data, err := json.MarshalIndent(open, "", "  ")
	if err != nil {
		return err
	}
	return s.replace(openFile, data)
}

// Append adds a finished episode to the history.
func (s *Store) Append(e Episode) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.dir, historyFile), os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	// A line cut short before must not swallow this one.
	line := append(data, '\n')
	if info, err := f.Stat(); err == nil && info.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, info.Size()-1); err == nil && last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	_, err = f.Write(line)
	return errors.Join(err, f.Close())
}

func (s *Store) rewrite(past []Episode) error {
	var data []byte
	for _, e := range past {
		line, err := json.Marshal(e)
		if err != nil {
			return err
		}
		data = append(append(data, line...), '\n')
	}
	return s.replace(historyFile, data)
}

func (s *Store) replace(name string, data []byte) error {
	tmp := filepath.Join(s.dir, name+".tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("cannot save the state: %w", err)
	}
	return os.Rename(tmp, filepath.Join(s.dir, name))
}
