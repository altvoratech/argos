package cli

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/episode"
	"github.com/altvoratech/argos/internal/lang"
	"github.com/altvoratech/argos/internal/notify"
)

var marks = map[check.Level]string{check.OK: "✓", check.Warning: "!", check.Critical: "✗", check.Unknown: "?"}

func printResults(w io.Writer, results []check.Result) {
	width, levels := 0, 8
	for _, r := range results {
		width = max(width, len(r.Name))
		levels = max(levels, utf8.RuneCountInString(lang.T(string(r.Level))))
	}
	for _, r := range results {
		fmt.Fprintf(w, "%s %-*s  %-*s  %s\n", marks[r.Level], levels, lang.T(string(r.Level)), width, r.Name, lang.Text(r.Message))
	}
}

func printAlert(w io.Writer, a episode.Alert, asJSON bool) {
	if asJSON {
		_ = writeJSON(w, a, "")
		return
	}
	fmt.Fprintf(w, "%s %s: %s\n", marks[a.Level], notify.Title(a), a.Text)
}

func printEpisode(w io.Writer, e episode.Episode) {
	end := lang.T("still open")
	if e.Ended != nil {
		end = check.Duration(e.Ended.Sub(e.Started))
	}
	fmt.Fprintf(w, "%s %s  %s  %s\n    %s\n", marks[e.Level], e.Started.Local().Format("2006-01-02 15:04:05"), e.Check, end, lang.Text(e.Message))
	if len(e.Writers) > 0 {
		names := make([]string, len(e.Writers))
		for i, writer := range e.Writers {
			names[i] = fmt.Sprintf("%s (%s)", check.Clean(writer.Name), check.Bytes(writer.Bytes))
		}
		fmt.Fprintln(w, "    "+lang.T("written by"), strings.Join(names, ", "))
	}
	if e.Ended != nil && e.Space != nil && e.Space.Consumed() > 0 {
		fmt.Fprintf(w, "    "+lang.T("took %s and gave back %.0f%%\n"), check.Bytes(e.Space.Consumed()), e.Space.Returned()*100)
	}
}
