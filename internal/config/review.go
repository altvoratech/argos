package config

import (
	"bytes"
	"fmt"
	"io/fs"
	"strings"
	"unicode"

	"github.com/pelletier/go-toml/v2/unstable"
)

// RuleEdit removes a named rule (table/name) or replaces its primary scope.
// Settings without a rule name use the full TOML key as their ID.
type RuleEdit struct {
	ID     string
	Remove bool
	Values []string
}

func reviewScope(table string) string {
	switch table {
	case "verify.forbid", "verify.frozen", "verify.same_keys", "verify.command", "verify.place", "guard.create", "guard.deny":
		return "files"
	case "verify.together":
		return "when"
	case "verify.reach":
		return "from"
	case "guard.skills.require":
		return "skills"
	}
	return ""
}

// Review applies only the user's selections, validating the complete batch before
// returning a preview. Never let a removal hide unknown keys or duplicate names.
func Review(data []byte, edits []RuleEdit) ([]byte, error) {
	if _, err := Parse(FileName, data); err != nil {
		return nil, err
	}
	if len(edits) == 0 {
		return data, nil
	}
	pending := make(map[string]RuleEdit, len(edits))
	needed := make(map[string]unstable.Kind)
	for _, e := range edits {
		if _, dup := pending[e.ID]; dup || e.Remove == (len(e.Values) != 0) {
			return nil, fmt.Errorf("%s: choose one removal or a non-empty replacement", e.ID)
		}
		for _, value := range e.Values {
			path := value
			if e.ID == "verify.root" {
				path = strings.TrimSuffix(path, "/")
			}
			if path == "." || !fs.ValidPath(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 {
				return nil, fmt.Errorf("%s: use non-empty project-relative values without . or .. components", e.ID)
			}
		}
		table, name, named := strings.Cut(e.ID, "/")
		switch e.ID {
		case "guard.skills.enabled", "guard.skills.check_context":
			if len(e.Values) != 1 || e.Values[0] != "false" {
				return nil, fmt.Errorf("%s: review can only set false", e.ID)
			}
			needed[e.ID] = unstable.KeyValue
		case "verify.root", "verify.required":
			if e.Remove {
				return nil, fmt.Errorf("%s: set a non-empty list", e.ID)
			}
			needed[e.ID] = unstable.KeyValue
		default:
			scope := reviewScope(table)
			removeOnly := e.Remove && (table == "verify.target" || table == "verify.variables")
			if !named || !namePattern.MatchString(name) || scope == "" && !removeOnly {
				return nil, fmt.Errorf("unknown rule: %s", e.ID)
			}
			needed[table] = unstable.ArrayTable
			needed[table+".name"] = unstable.KeyValue
			needed[table+"."+scope] = unstable.KeyValue
		}
		for i := strings.LastIndexByte(table, '.'); i >= 0; i = strings.LastIndexByte(table, '.') {
			table = table[:i]
			needed[table] = unstable.Table
		}
		pending[e.ID] = e
	}

	blocks, err := reviewBlocks(data, needed)
	if err != nil {
		return nil, err
	}
	// A lone [[verify.*]] also enables [verify] (including secret detection).
	// Keep that implicit parent when removing the last rule in a section.
	parents := make(map[string]bool)
	for _, b := range blocks {
		if !pending[b.id].Remove {
			parent, _, _ := strings.Cut(b.table, ".")
			parents[parent] = true
			if b.table == "guard.skills" || b.table == "guard.skills.require" {
				parents["guard.skills"] = true
			}
		}
	}
	var out bytes.Buffer
	var p unstable.Parser
	pos := 0
	for i, b := range blocks {
		e, named := pending[b.id]
		if !named && !(needed[b.table] == unstable.Table && (b.table == "verify" || b.table == "guard.skills")) {
			continue
		}
		end := len(data)
		if i+1 < len(blocks) {
			end = blocks[i+1].start
		}
		part := data[b.start:end]
		out.Write(data[pos:b.start])
		pos = end
		p.Reset(part)
		p.KeepComments = e.Remove
		if e.Remove {
			parent := b.table[:strings.LastIndexByte(b.table, '.')]
			if !parents[parent] {
				out.WriteString("[" + parent + "]" + reviewNewline(part))
				parents[parent] = true
			}
			for p.NextExpression() {
				writeReviewComments(&out, part, p.Expression())
			}
			delete(pending, b.id)
		} else {
			changes := b.replace(&p, pending)
			at := 0
			for _, change := range changes {
				out.Write(part[at:change.start])
				out.WriteString(change.text)
				at = change.end
			}
			out.Write(part[at:])
		}
		if err := p.Error(); err != nil {
			return nil, fmt.Errorf("cannot edit %s: %w", FileName, err)
		}
	}
	for id := range pending {
		return nil, fmt.Errorf("%s: no matching rule or setting in %s", id, FileName)
	}
	out.Write(data[pos:])
	if _, err := Parse(FileName, out.Bytes()); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

type reviewBlock struct {
	table, id string
	start     int
}

// Index actual TOML headers, not lines resembling headers inside strings. Names
// may come after the field to edit. Case aliases can shadow the intended rule.
func reviewBlocks(data []byte, needed map[string]unstable.Kind) ([]reviewBlock, error) {
	var blocks []reviewBlock
	var table string
	var p unstable.Parser
	p.Reset(data)
	for p.NextExpression() {
		n := p.Expression()
		keys := n.Key()
		keys.Next()
		key := string(keys.Node().Data)
		for keys.Next() {
			key += "." + string(keys.Node().Data)
		}
		full := key
		if n.Kind == unstable.KeyValue {
			if table != "" {
				full = table + "." + key
			}
			if key == "name" && needed[table] == unstable.ArrayTable {
				blocks[len(blocks)-1].id = table + "/" + string(n.Value().Data)
			}
		} else {
			table = key
			start := bytes.LastIndexByte(data[:n.Child().Raw.Offset], '\n') + 1
			blocks = append(blocks, reviewBlock{table: table, start: start})
		}
		lower := strings.ToLower(full)
		if kind, ok := needed[lower]; ok && (full != lower || n.Kind != kind || n.Kind == unstable.KeyValue && strings.Contains(key, ".")) {
			return nil, fmt.Errorf("review needs standard lower-case tables for %s; edit %s by hand", full, FileName)
		}
	}
	if err := p.Error(); err != nil {
		return nil, fmt.Errorf("cannot edit %s: %w", FileName, err)
	}
	return blocks, nil
}

func (b reviewBlock) replace(p *unstable.Parser, pending map[string]RuleEdit) []setupEdit {
	data := p.Data()
	var changes []setupEdit
	for p.NextExpression() {
		n := p.Expression()
		if n.Kind != unstable.KeyValue {
			continue
		}
		keys := n.Key()
		keys.Next()
		key := string(keys.Node().Data)
		id := b.table + "." + key
		if b.id != "" && key == reviewScope(b.table) {
			id = b.id
		}
		e, ok := pending[id]
		if !ok {
			continue
		}
		v := n.Value()
		switch {
		case v.Kind == unstable.Bool:
			changes = setBool(changes, p, v, false)
		case v.Child() == nil:
			// Empty arrays have no element ranges. Insert after the opening '['.
			r := keys.Node().Raw
			start := int(r.Offset + r.Length)
			at := start + bytes.IndexByte(data[start:], '[') + 1
			changes = append(changes, setupEdit{at, at, fileList(e.Values)})
		default:
			changes = setFiles(changes, data, v, e.Values)
		}
		delete(pending, id)
	}
	// These rules allow an omitted files key (all files).
	if e, ok := pending[b.id]; ok && (b.table == "verify.forbid" || b.table == "verify.command" || b.table == "guard.deny") {
		at := bytes.IndexAny(data, "\r\n")
		changes = append(changes, setupEdit{at, at, reviewNewline(data) + "files = [" + fileList(e.Values) + "]"})
		delete(pending, b.id)
	}
	return changes
}

func reviewNewline(data []byte) string {
	if bytes.Contains(data, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}

// With KeepComments, trailing comments are siblings and comments inside arrays
// are descendants. Keep both, but never copy a '#' from a multiline string.
func writeReviewComments(out *bytes.Buffer, data []byte, n *unstable.Node) {
	for ; n != nil; n = n.Next() {
		if n.Kind == unstable.Comment {
			at := int(n.Raw.Offset)
			start := bytes.LastIndexByte(data[:at], '\n') + 1
			if len(bytes.TrimSpace(data[start:at])) != 0 {
				start = at
			}
			end := bytes.IndexByte(data[at:], '\n')
			if end < 0 {
				out.Write(data[start:])
			} else {
				out.Write(data[start : at+end+1])
			}
		}
		writeReviewComments(out, data, n.Child())
	}
}
