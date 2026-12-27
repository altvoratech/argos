package config

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2/unstable"
)

// SetupOptions changes only the selected settings. Nil pointers, a nil Files
// slice and an empty OnMissing leave their respective settings alone.
type SetupOptions struct {
	Structure     *bool
	Enabled       *bool
	OnMissing     string
	Files         []string
	CheckContext  *bool
	Documentation bool

	// Documentation suggestions only add missing settings and new rules.
	Root     []string
	Required []string
	Together []Together
}

func (o SetupOptions) Changes() bool {
	return o.Structure != nil || o.Enabled != nil || o.OnMissing != "" || o.Files != nil ||
		o.CheckContext != nil || o.Documentation || o.docs()
}

func (o SetupOptions) docs() bool {
	return len(o.Root)+len(o.Required)+len(o.Together) != 0
}

// Configure returns the validated configuration for the setup preview. Work on
// source ranges, not a re-encoding: comments and hand-written rules must survive.
func Configure(data []byte, opts SetupOptions) ([]byte, error) {
	if opts.Files != nil && len(opts.Files) == 0 {
		return nil, fmt.Errorf("guard.skills.require/argos: set files")
	}
	if opts.Changes() {
		// Decode before editing to identify the rule even when name follows files.
		// Check cross-field constraints after adding the selected tables together.
		c, err := decode(FileName, bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		data, err = c.configure(data, opts)
		if err != nil {
			return nil, err
		}
	}
	if _, err := Parse(FileName, data); err != nil {
		return nil, err
	}
	return data, nil
}

type setupEdit struct {
	start, end int
	text       string
}

// The config decoder also accepts case aliases. Don't create a second spelling
// of a setting, or mistake an inline array for a list of table headers.
func (o SetupOptions) editable(key string, kind unstable.Kind) bool {
	lower := strings.ToLower(key)
	switch lower {
	case "verify":
		if o.Structure == nil && !o.docs() {
			return true
		}
	case "verify.structure":
		if o.Structure == nil {
			return true
		}
	case "verify.together":
		if len(o.Together) == 0 {
			return true
		}
	case "guard", "guard.skills", "guard.skills.enabled", "guard.skills.on_missing", "guard.skills.check_context":
		if o.Enabled == nil && o.OnMissing == "" && o.Files == nil && o.CheckContext == nil && !o.Documentation {
			return true
		}
	case "guard.skills.require", "guard.skills.require.name", "guard.skills.require.files",
		"guard.skills.require.skills", "guard.skills.require.on":
		if o.Files == nil && !o.Documentation {
			return true
		}
	default:
		return true
	}
	if key != lower {
		return false
	}
	switch key {
	case "guard", "guard.skills", "verify":
		return kind == unstable.Table
	case "guard.skills.require", "verify.together":
		return kind == unstable.ArrayTable
	}
	return true
}

func (c *Config) configure(data []byte, requested SetupOptions) ([]byte, error) {
	opts := requested
	if c.Verify != nil {
		if len(opts.Root) != 0 && c.Verify.Root != nil {
			return nil, fmt.Errorf("verify.root is already configured")
		}
		if len(opts.Required) != 0 && c.Verify.Required != nil {
			return nil, fmt.Errorf("verify.required is already configured")
		}
	}
	argos := -1
	if opts.Files != nil && c.Guard != nil && c.Guard.Skills != nil {
		for i, r := range c.Guard.Skills.Require {
			if r.Name != "argos" {
				continue
			}
			if !slices.Equal(r.Skills, []string{"argos"}) || r.On != nil && !slices.Equal(r.On, []string{"write"}) {
				return nil, fmt.Errorf("guard.skills.require/argos has custom skills or actions; edit files in %s by hand", FileName)
			}
			argos = i
		}
	}

	nl := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		nl = "\r\n"
	}
	var edits []setupEdit
	var table string
	var verify, skills int // End of the header line, zero for a missing table.
	rule := -1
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
		if n.Kind != unstable.KeyValue {
			table = key
		} else if table != "" {
			key = table + "." + key
		}

		if !requested.editable(key, n.Kind) {
			return nil, fmt.Errorf("setup needs standard lower-case tables for %s; edit %s by hand", key, FileName)
		}
		if n.Kind != unstable.KeyValue {
			switch table {
			case "verify", "guard.skills":
				start := int(n.Child().Raw.Offset)
				end := bytes.IndexAny(data[start:], "\r\n")
				if end < 0 {
					end = len(data) - start
				}
				if table == "verify" {
					verify = start + end
				} else {
					skills = start + end
				}
			case "guard.skills.require":
				rule++
			}
			continue
		}

		v := n.Value()
		switch {
		case key == "verify.structure" && opts.Structure != nil:
			edits = setBool(edits, &p, v, *opts.Structure)
			opts.Structure = nil
		case key == "guard.skills.enabled" && opts.Enabled != nil:
			edits = setBool(edits, &p, v, *opts.Enabled)
			opts.Enabled = nil
		case key == "guard.skills.check_context" && opts.CheckContext != nil:
			edits = setBool(edits, &p, v, *opts.CheckContext)
			opts.CheckContext = nil
		case key == "guard.skills.on_missing" && opts.OnMissing != "":
			edits = setString(edits, data, v, opts.OnMissing)
			opts.OnMissing = ""
		case key == "guard.skills.require.files" && argos >= 0 && rule == argos:
			edits = setFiles(edits, data, v, opts.Files)
			opts.Files = nil
		}
	}
	if err := p.Error(); err != nil {
		return nil, fmt.Errorf("cannot edit %s: %w", FileName, err)
	}

	// Insert missing keys just below their header. New sections go at the end,
	// outside any commented examples, retaining the final newline convention.
	var sections []string
	add := func(at int, header, fields string) {
		if at == 0 {
			sections = append(sections, header+nl+fields)
			return
		}
		edits = append(edits, setupEdit{at, at, nl + fields})
	}
	var checks []string
	if opts.Structure != nil {
		checks = append(checks, "structure = "+strconv.FormatBool(*opts.Structure))
	}
	if len(opts.Root) != 0 {
		checks = append(checks, "root = ["+fileList(opts.Root)+"]")
	}
	if len(opts.Required) != 0 {
		checks = append(checks, "required = ["+fileList(opts.Required)+"]")
	}
	if len(checks) != 0 {
		add(verify, "[verify]", strings.Join(checks, nl))
	}
	for _, rule := range opts.Together {
		fields := []string{
			"name = " + strconv.Quote(rule.Name),
			"when = [" + fileList(rule.When) + "]",
			"require = [" + fileList(rule.Require) + "]",
		}
		if len(rule.Except) != 0 {
			fields = append(fields, "except = ["+fileList(rule.Except)+"]")
		}
		if rule.Message != "" {
			fields = append(fields, "message = "+strconv.Quote(rule.Message))
		}
		add(0, "[[verify.together]]", strings.Join(fields, nl))
	}
	var settings []string
	if opts.Enabled != nil {
		settings = append(settings, "enabled = "+strconv.FormatBool(*opts.Enabled))
	}
	if opts.OnMissing != "" {
		settings = append(settings, "on_missing = "+strconv.Quote(opts.OnMissing))
	}
	if opts.CheckContext != nil {
		settings = append(settings, "check_context = "+strconv.FormatBool(*opts.CheckContext))
	}
	if len(settings) != 0 {
		add(skills, "[guard.skills]", strings.Join(settings, nl))
	}
	if opts.Files != nil {
		add(0, "[[guard.skills.require]]", `name = "argos"`+nl+`files = [`+fileList(opts.Files)+`]`+nl+`skills = ["argos"]`+nl+`on = ["write"]`)
	}
	if opts.Documentation {
		add(0, "[[guard.skills.require]]", strings.Join([]string{
			`name = "documentation"`, `files = ["*.md", "*.mdx"]`,
			`skills = ["argos", "argos-reconcile"]`, `on = ["write"]`,
		}, nl))
	}
	if len(sections) != 0 {
		at := len(bytes.TrimRight(data, "\r\n"))
		edits = append(edits, setupEdit{at, at, nl + nl + strings.Join(sections, nl+nl)})
	}
	if len(edits) == 0 {
		return data, nil
	}
	slices.SortStableFunc(edits, func(a, b setupEdit) int { return cmp.Compare(a.start, b.start) })
	var out bytes.Buffer
	out.Grow(len(data))
	pos := 0
	for _, edit := range edits {
		out.Write(data[pos:edit.start])
		out.WriteString(edit.text)
		pos = edit.end
	}
	out.Write(data[pos:])
	return out.Bytes(), nil
}

func setBool(edits []setupEdit, p *unstable.Parser, v *unstable.Node, value bool) []setupEdit {
	text := strconv.FormatBool(value)
	if string(v.Data) == text {
		return edits
	}
	r := p.Range(v.Data)
	return append(edits, setupEdit{int(r.Offset), int(r.Offset + r.Length), text})
}

func setString(edits []setupEdit, data []byte, v *unstable.Node, value string) []setupEdit {
	if string(v.Data) == value {
		return edits
	}
	start := int(v.Raw.Offset)
	text := strconv.Quote(value)
	if data[start] == '\'' && !strings.ContainsAny(value, "'\r\n") {
		text = "'" + value + "'"
	}
	return append(edits, setupEdit{start, start + int(v.Raw.Length), text})
}

func fileList(files []string) string {
	var b strings.Builder
	for i, file := range files {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(strconv.Quote(file))
	}
	return b.String()
}

// Edit individual array elements so even comments inside a multiline list survive.
func setFiles(edits []setupEdit, data []byte, v *unstable.Node, files []string) []setupEdit {
	var end, i int
	items := v.Children()
	for items.Next() {
		item := items.Node()
		start := int(item.Raw.Offset)
		if i < len(files) {
			edits = setString(edits, data, item, files[i])
		} else if !bytes.Contains(data[end:start], []byte("#")) {
			edits = append(edits, setupEdit{end, start + int(item.Raw.Length), ""})
		} else {
			// Remove the separator, skipping commas in comments.
			comment := false
			for j := end; j < start; j++ {
				if data[j] == '#' {
					comment = true
				} else if data[j] == '\n' {
					comment = false
				} else if !comment && data[j] == ',' {
					edits = append(edits, setupEdit{j, j + 1, ""})
					break
				}
			}
			edits = append(edits, setupEdit{start, start + int(item.Raw.Length), ""})
		}
		end = start + int(item.Raw.Length)
		i++
	}
	if i > 0 && i < len(files) {
		edits = append(edits, setupEdit{end, end, ", " + fileList(files[i:])})
	}
	return edits
}
