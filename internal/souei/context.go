package souei

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Context separates current dependents from comparisons of previously saved scans.
type Context struct {
	Files    int
	Affected []string
	History  []string
}

// ProjectContext runs a disposable scan and reads existing history, if present.
func ProjectContext(ctx context.Context, root string, changed []string) (Context, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return Context{}, err
	}
	program, err := Find(root)
	if err != nil {
		return Context{}, err
	}
	m, err := Scan(ctx, program, root, false)
	if err != nil {
		// Scan errors may include arbitrary output from the subprocess.
		return Context{}, errors.Join(ctx.Err(), errors.New("could not scan the project with Souei"))
	}
	history, err := savedHistory(ctx, program, root)
	if err != nil {
		return Context{}, err
	}
	return Context{Files: len(m.Files), Affected: m.dependents(changed), History: history}, nil
}

// Start all changes together: shared subgraphs need only one visit, and a cycle
// cannot make a changed file appear among its own dependents.
func (m *Map) dependents(changed []string) []string {
	seen := make(map[string]bool)
	var queue []string
	add := func(name string) {
		if !seen[name] && m.Files[name] != nil && fs.ValidPath(name) && name != "." {
			seen[name] = true
			queue = append(queue, name)
		}
	}
	for _, name := range changed {
		add(name)
	}
	start := len(queue)
	for i := 0; i < len(queue); i++ {
		for _, user := range m.Files[queue[i]].UsedBy {
			add(user)
		}
	}
	affected := queue[start:]
	slices.Sort(affected)
	return affected
}

func savedHistory(ctx context.Context, program, root string) ([]string, error) {
	file := root
	for _, part := range []string{"souei", "out", "souei.db"} {
		file = filepath.Join(file, part)
		info, err := os.Lstat(file)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil || (part != "souei.db" && !info.IsDir()) || (part == "souei.db" && !info.Mode().IsRegular()) {
			return nil, errors.New("cannot read Souei history at souei/out/souei.db")
		}
	}

	// --input locates the database next to the report and bypasses Souei's
	// automatic migration of old reports. Neither command needs the map itself.
	input := filepath.Join(filepath.Dir(file), "souei.json")
	var previous, latest int
	var lastID int
	err := historyLines(ctx, program, input, "history", func(line []byte) bool {
		// Only interpret record prefixes. Subjects and notes can span lines.
		if !bytes.HasPrefix(line, []byte("#")) {
			return lastID != 0
		}
		number, rest, _ := bytes.Cut(line[1:], []byte("  "))
		id, err := strconv.Atoi(string(number))
		if err != nil || id <= lastID {
			return lastID != 0
		}
		switch {
		case bytes.HasPrefix(rest, []byte("scan  ")):
			previous, latest = latest, id
		case bytes.HasPrefix(rest, []byte("git   ")):
			// Imported commits are not scans and may no longer have maps.
		default:
			return lastID != 0
		}
		lastID = id
		return true
	})
	if err != nil || latest == 0 {
		return nil, err
	}
	if previous == 0 {
		return []string{fmt.Sprintf("Saved scan #%d", latest)}, nil
	}
	var added, removed, modified int
	err = historyLines(ctx, program, input, "diff", func(line []byte) bool {
		if len(line) < 3 || line[1] != ' ' {
			return false
		}
		switch line[0] {
		case '+':
			added++
		case '-':
			removed++
		case '~':
			modified++
		default:
			return false
		}
		return true
	}, strconv.Itoa(previous), strconv.Itoa(latest))
	if err != nil {
		return nil, err
	}
	// A diff includes interface entries as well as source files.
	return []string{fmt.Sprintf("Saved scans #%d to #%d: %d added, %d removed, %d modified", previous, latest, added, removed, modified)}, nil
}

// Stream the journal rather than retaining a project's unbounded notes or paths.
func historyLines(ctx context.Context, program, input, command string, accept func([]byte) bool, ids ...string) error {
	args := append([]string{command, "--input", input}, ids...)
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "GIT_") }), "NO_COLOR=1")
	failure := fmt.Errorf("could not read Souei %s for the saved project history", command)
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return errors.Join(ctx.Err(), failure)
	}
	// Only the first few bytes matter, even for a very long note.
	reader := bufio.NewReader(out)
	continuation := false
	for {
		var line []byte
		var more bool
		line, more, err = reader.ReadLine()
		if err != nil {
			break
		}
		if !continuation && !accept(line) {
			out.Close()
			cmd.Wait()
			return fmt.Errorf("unexpected Souei %s format", command)
		}
		continuation = more
	}
	out.Close()
	if waitErr := cmd.Wait(); waitErr != nil || err != io.EOF {
		return errors.Join(ctx.Err(), failure)
	}
	return nil
}
