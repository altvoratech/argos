package setup

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// A backup contains only replacements, never credentials from other inputs
// reviewed by the plan (such as argos.toml). Settings themselves are private.
type replacement struct {
	Path   string            `json:"path"`
	Before []byte            `json:"before"`
	After  [sha256.Size]byte `json:"after"`
}

// Three agent files, two skills and four references, including base64 overhead.
const maxBackup = 13 << 20

func (p *Plan) backupFile(file string) (*change, error) {
	c, err := p.inspect(file, maxBackup)
	if err != nil {
		return nil, err
	}
	if c.before.info != nil && c.before.info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("backup must be private to the current user")
	}
	return c, nil
}

// PlanBackup snapshots the same bytes that Apply will recheck after consent.
func (p *Plan) PlanBackup(store *Plan, file string) error {
	c, err := store.backupFile(file)
	if err != nil {
		return err
	}
	var files []replacement
	for _, f := range p.files {
		if f.remove || f.after != nil && f.before.info == nil {
			return errors.New("only replacements can be backed up")
		}
		if f.after != nil {
			files = append(files, replacement{f.rel, f.before.data, sha256.Sum256(f.after)})
		}
	}
	data, err := json.Marshal(files)
	if err != nil {
		return err
	}
	if len(data) > maxBackup {
		return ErrTooLarge
	}
	c.reviewed = true
	return store.Put(file, data)
}

// PlanRestore refuses to recreate removed files or overwrite subsequent edits.
// Only the caller's fixed list of destinations is valid in this scope.
func (p *Plan) PlanRestore(store *Plan, file string, allowed []string) ([]string, error) {
	c, err := store.backupFile(file)
	if err != nil {
		return nil, err
	}
	if c.before.info == nil {
		return nil, errors.New("no update backup for this scope")
	}
	var files []replacement
	invalid := errors.New("invalid update backup for this scope")
	if json.Unmarshal(c.before.data, &files) != nil || len(files) == 0 || len(files) > len(allowed) {
		return nil, invalid
	}
	var paths []string
	for _, f := range files {
		if !slices.Contains(allowed, f.Path) || f.Before == nil || len(f.Before) > 1<<20 || p.lookup(f.Path) != nil {
			return nil, invalid
		}
		current, err := p.ReadLimit(f.Path, 1<<20)
		if err != nil {
			return nil, err
		}
		if current == nil || sha256.Sum256(current) != f.After {
			if current != nil && bytes.Equal(current, f.Before) {
				continue
			}
			return nil, fmt.Errorf("%s changed or was removed since the update; refusing rollback", f.Path)
		}
		if err := p.Put(f.Path, f.Before); err != nil {
			return nil, err
		}
		paths = append(paths, f.Path)
	}
	return paths, nil
}
