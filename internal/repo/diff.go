package repo

import (
	"regexp"
	"strconv"
	"strings"
)

var hunk = regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// parse reads the added lines and the names of the files that remain in a diff made with format.
func parse(diff []byte) (added []Block, present []string) {
	name, removedFile := "", false
	var text strings.Builder
	first, line := 0, 0
	// Lines left in the hunk. An added line may look like a header, so only the counts tell
	// them apart.
	minus, plus := 0, 0
	flush := func() {
		// With --text, binary files arrive as lines too.
		if text.Len() > 0 && !strings.Contains(text.String(), "\x00") {
			added = append(added, Block{name, first, text.String()})
		}
		text.Reset()
	}
	finish := func() {
		flush()
		if name != "" && !removedFile {
			present = append(present, name)
		}
	}
	for row := range strings.Lines(string(diff)) {
		row = strings.TrimSuffix(row, "\n")
		if minus > 0 || plus > 0 {
			switch {
			case strings.HasPrefix(row, "-"):
				minus--
			case strings.HasPrefix(row, "+"):
				if text.Len() == 0 {
					first = line
				}
				text.WriteString(row[1:])
				text.WriteByte('\n')
				plus--
				line++
			case strings.HasPrefix(row, `\`):
			default:
				flush()
				minus--
				plus--
				line++
			}
			continue
		}
		if m := hunk.FindStringSubmatch(row); m != nil {
			flush()
			minus, plus = count(m[1]), count(m[3])
			line, _ = strconv.Atoi(m[2])
		} else if rest, ok := strings.CutPrefix(row, "diff --git "); ok {
			finish()
			name, removedFile = destination(rest), false
		} else if rest, ok := strings.CutPrefix(row, "rename to "); ok {
			name = unquote(rest)
		} else if rest, ok := strings.CutPrefix(row, "copy to "); ok {
			name = unquote(rest)
		} else if strings.HasPrefix(row, "deleted file mode ") {
			removedFile = true
		}
	}
	finish()
	return added, present
}

func count(s string) int {
	if s == "" {
		return 1
	}
	n, _ := strconv.Atoi(s)
	return n
}

// destination reads "a/X b/X". Both sides are equal unless the file was renamed, and then
// "rename to" gives the name.
func destination(s string) string {
	if i := strings.LastIndex(s, ` "b/`); i >= 0 {
		return strings.TrimPrefix(unquote(s[i+1:]), "b/")
	}
	return strings.TrimPrefix(s[len(s)/2+1:], "b/")
}

// unquote decodes a name with special characters, which Git writes between quotes.
func unquote(s string) string {
	if strings.HasPrefix(s, `"`) {
		if name, err := strconv.Unquote(s); err == nil {
			return name
		}
	}
	return s
}
