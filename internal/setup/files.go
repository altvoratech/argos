package setup

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/altvoratech/argos/internal/privatefile"
)

// Plan keeps the inputs to a preview as well as its proposed outputs.
type Plan struct {
	root     string
	files    []*change
	hooksDir string
	mask     os.FileMode
}

type change struct {
	rel         string
	before      snapshot
	after       []byte // non-nil for writes, even empty files
	reviewed    bool   // contents returned by Read or ReadLimit
	remove      bool
	executable  bool         // only for newly created hooks
	restoreMode *os.FileMode // original permissions of an archived file
}

type snapshot struct {
	info    os.FileInfo
	data    []byte
	private bool
}

func New(root string) *Plan { return &Plan{root: root} }

// NewUser creates private files (0600) and directories (0700) without
// changing the permissions of existing files or directories.
func NewUser(root string) *Plan { return &Plan{root: root, mask: 0o077} }

func (p *Plan) lookup(rel string) *change {
	for _, c := range p.files {
		if c.rel == rel {
			return c
		}
	}
	return nil
}

// Read returns the original contents, or nil for a missing file.
func (p *Plan) Read(rel string) ([]byte, error) { return p.ReadLimit(rel, -1) }

var ErrTooLarge = errors.New("file exceeds size limit")

// ReadLimit bounds the size of a document before loading it into memory.
func (p *Plan) ReadLimit(rel string, maxBytes int64) ([]byte, error) {
	c, err := p.inspect(rel, maxBytes)
	if err != nil {
		return nil, err
	}
	c.reviewed = true
	return bytes.Clone(c.before.data), nil
}

func (p *Plan) inspect(rel string, maxBytes int64) (*change, error) {
	c := p.lookup(rel)
	if c == nil {
		before, err := p.load(rel, maxBytes)
		if err != nil {
			return nil, err
		}
		c = &change{rel: rel, before: before}
		p.files = append(p.files, c)
	} else if maxBytes >= 0 && int64(len(c.before.data)) > maxBytes {
		return nil, fmt.Errorf("%s: %w", rel, ErrTooLarge)
	}
	return c, nil
}

func (p *Plan) load(rel string, limit int64) (snapshot, error) {
	dir, err := p.parent(rel, nil)
	if err != nil {
		return snapshot{}, err
	}
	if dir != nil {
		defer dir.Close()
	}
	return read(dir, rel, limit)
}

// Result reads the bytes that will be present after a successful Apply.
func (p *Plan) Result(rel string) ([]byte, error) {
	if c := p.lookup(rel); c != nil {
		if c.remove {
			return nil, nil
		}
		if c.after != nil {
			return bytes.Clone(c.after), nil
		}
	}
	return p.Read(rel)
}

// Pending lists planned writes (true) and removals (false), not preview inputs.
func (p *Plan) Pending() iter.Seq2[string, bool] {
	return func(yield func(string, bool) bool) {
		for _, c := range p.files {
			if (c.after != nil || c.remove) && !yield(c.rel, !c.remove) {
				return
			}
		}
	}
}

// Put can create a new file, but only Read authorizes planning a replacement.
func (p *Plan) Put(rel string, data []byte) error {
	c := p.lookup(rel)
	if c == nil {
		old, err := p.load(rel, 0)
		if errors.Is(err, ErrTooLarge) || old.info != nil {
			return fmt.Errorf("%s: %w; read before replacing", rel, os.ErrExist)
		}
		if err != nil {
			return err
		}
		c = &change{rel: rel}
		p.files = append(p.files, c)
	}
	c.remove = false
	if c.before.info != nil && bytes.Equal(data, c.before.data) {
		c.after = nil
	} else {
		c.after = append([]byte{}, data...)
	}
	return nil
}

// Remove schedules deletion of an existing file reviewed by Read or ReadLimit.
func (p *Plan) Remove(rel string) error {
	c := p.lookup(rel)
	if c == nil || !c.reviewed {
		return fmt.Errorf("%s: read before removing", rel)
	}
	if c.before.info == nil {
		return fmt.Errorf("%s: %w", rel, os.ErrNotExist)
	}
	c.after = nil
	c.remove = true
	return nil
}

// Pin each directory before descending. Even links within the project are
// not destinations the user selected. Retain parents of newly made directories
// so a failed Apply can remove them in reverse order if still empty.
type createdDir struct {
	parent *os.Root
	name   string
}

func (p *Plan) parent(rel string, created *[]createdDir) (*os.Root, error) {
	if !fs.ValidPath(rel) || rel == "." || filepath.ToSlash(rel) != rel || !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("invalid project file path %q", rel)
	}
	info, err := os.Lstat(p.root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s: expected a directory, not a file or link", p.root)
	}
	dir, err := os.OpenRoot(p.root)
	if err != nil {
		return nil, err
	}
	for part := range strings.SplitSeq(path.Dir(rel), "/") {
		if part == "." {
			break
		}
		info, err := dir.Lstat(part)
		missing := errors.Is(err, os.ErrNotExist)
		if missing {
			if created == nil {
				dir.Close()
				return nil, nil
			}
			err = dir.Mkdir(part, 0o755&^p.mask)
		} else if err == nil && !info.IsDir() {
			err = fmt.Errorf("%s: %s must be a directory, not a file or link", rel, part)
		}
		if err != nil {
			dir.Close()
			return nil, err
		}
		next, err := dir.OpenRoot(part)
		if missing {
			*created = append(*created, createdDir{dir, part})
		} else {
			dir.Close()
		}
		if err != nil {
			return nil, err
		}
		dir = next
	}
	return dir, nil
}

func read(dir *os.Root, rel string, limit int64) (snapshot, error) {
	if dir == nil {
		return snapshot{}, nil
	}
	name := path.Base(rel)
	info, err := dir.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return snapshot{}, nil
	}
	if err != nil {
		return snapshot{}, err
	}
	if !info.Mode().IsRegular() {
		return snapshot{}, fmt.Errorf("%s must be a regular file, not a link or directory", rel)
	}
	if limit >= 0 && info.Size() > limit {
		return snapshot{}, fmt.Errorf("%s: %w", rel, ErrTooLarge)
	}
	f, err := dir.Open(name)
	if err != nil {
		return snapshot{}, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return snapshot{}, err
	}
	if !os.SameFile(info, opened) {
		return snapshot{}, fmt.Errorf("%s changed while opening", rel)
	}
	data, err := io.ReadAll(io.LimitReader(f, info.Size()+1))
	if err != nil {
		return snapshot{}, err
	}
	if int64(len(data)) != info.Size() {
		return snapshot{}, fmt.Errorf("%s changed while reading", rel)
	}
	return snapshot{info: info, data: data, private: privatefile.Private(f, opened)}, nil
}

func (s snapshot) check(dir *os.Root, rel string) error {
	now, err := read(dir, rel, int64(len(s.data)))
	if err != nil && !errors.Is(err, ErrTooLarge) {
		return err
	}
	if err == nil && s.info == nil && now.info == nil {
		return nil
	}
	if os.SameFile(s.info, now.info) && s.info.Mode() == now.info.Mode() && s.private == now.private && bytes.Equal(s.data, now.data) {
		return nil
	}
	return fmt.Errorf("%s changed during setup", rel)
}

type staged struct {
	*change
	dir       *os.Root
	temp, old string
	written   snapshot
}

func (s *staged) stage(mask os.FileMode) error {
	temp := ".argos-" + rand.Text()
	mode := os.FileMode(0o644)
	if s.before.info != nil {
		old := temp + "-old"
		if err := s.dir.Link(path.Base(s.rel), old); err != nil {
			return err
		}
		s.old = old
		if s.remove {
			return nil
		}
		mode = 0o600
	} else if s.restoreMode != nil {
		mode = 0o600
	} else if s.executable {
		mode = 0o755
	}
	f, err := s.dir.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode&^mask)
	if err != nil {
		return err
	}
	s.temp = temp
	if mask == 0o077 || s.before.private {
		err = privatefile.Restrict(f)
	}
	if err == nil {
		_, err = f.Write(s.after)
	}
	if err == nil && s.before.info != nil {
		err = f.Chmod(s.before.info.Mode())
	} else if err == nil && s.restoreMode != nil {
		err = f.Chmod(*s.restoreMode)
	}
	if err == nil {
		s.written.info, err = f.Stat()
		s.written.data = s.after
		if err == nil {
			s.written.private = privatefile.Private(f, s.written.info)
		}
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if s.executable && filepath.Separator != '\\' && s.written.info.Mode()&0o500 != 0o500 {
		return errors.New("file creation mask prevents reading or executing the hook")
	}
	return nil
}

func (s *staged) publish() error {
	name := path.Base(s.rel)
	if s.old == "" {
		// Link publishes the complete file only if the name is still free.
		return s.dir.Link(s.temp, name)
	}
	if err := s.before.check(s.dir, s.rel); err != nil {
		return err
	}
	if s.remove {
		return s.dir.Remove(name)
	}
	if err := s.dir.Rename(s.temp, name); err != nil {
		return err
	}
	s.temp = ""
	return nil
}

func (s *staged) rollback() error {
	if s.remove {
		// Restore only into a free name. Leave the backup on conflict.
		if err := s.dir.Link(s.old, path.Base(s.rel)); err != nil {
			s.old = ""
			return err
		}
		return nil
	}
	// Never undo a subsequent edit made to one of our outputs.
	if err := s.written.check(s.dir, s.rel); err != nil {
		return err
	}
	if s.old == "" {
		return s.dir.Remove(path.Base(s.rel))
	}
	// Keep the backup if restoration itself fails.
	old := s.old
	s.old = ""
	return s.dir.Rename(old, path.Base(s.rel))
}

// Apply stages all outputs before publishing any. Hard links keep the original
// inodes available for rollback if a later publication fails.
func (p *Plan) Apply() (err error) {
	if p.hooksDir != "" {
		dir, err := gitHooksDir(p.root)
		if err != nil {
			return err
		}
		if dir != p.hooksDir {
			return errors.New("Git hooks directory changed during setup")
		}
	}
	for _, c := range p.files {
		dir, err := p.parent(c.rel, nil)
		if err != nil {
			return err
		}
		err = c.before.check(dir, c.rel)
		if dir != nil {
			dir.Close()
		}
		if err != nil {
			return err
		}
	}

	var created []createdDir
	defer func() {
		for i := len(created) - 1; i >= 0; i-- {
			d := created[i]
			if err != nil {
				d.parent.Remove(d.name)
			}
			d.parent.Close()
		}
	}()
	var writes []*staged
	for _, c := range p.files {
		if c.after == nil && !c.remove {
			continue
		}
		var mkdirs *[]createdDir
		if c.before.info == nil {
			mkdirs = &created
		}
		dir, err := p.parent(c.rel, mkdirs)
		if err != nil {
			return err
		}
		if dir == nil {
			return fmt.Errorf("%s changed during setup", c.rel)
		}
		defer dir.Close()
		s := &staged{change: c, dir: dir}
		defer func() {
			if s.temp != "" {
				dir.Remove(s.temp)
			}
			if s.old != "" {
				dir.Remove(s.old)
			}
		}()
		if err := s.stage(p.mask); err != nil {
			return fmt.Errorf("stage %s: %w", c.rel, err)
		}
		writes = append(writes, s)
	}
	for _, s := range writes {
		if err := s.publish(); err != nil {
			return fmt.Errorf("install %s: %w", s.rel, err)
		}
		defer func() {
			if err != nil {
				err = errors.Join(err, s.rollback())
			}
		}()
	}
	return nil
}
