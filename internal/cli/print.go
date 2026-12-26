package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/episode"
	"github.com/altvoratech/argos/internal/notify"
)

var marks = map[check.Level]string{check.OK: "✓", check.Warning: "!", check.Critical: "✗", check.Unknown: "?"}

func printResults(w io.Writer, results []check.Result) {
	width := 0
	for _, r := range results {
		width = max(width, len(r.Name))
	}
	for _, r := range results {
		fmt.Fprintf(w, "%s %-8s  %-*s  %s\n", marks[r.Level], r.Level, width, r.Name, r.Message)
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
	end := "still open"
	if e.Ended != nil {
		end = check.Duration(e.Ended.Sub(e.Started))
	}
	fmt.Fprintf(w, "%s %s  %s  %s\n    %s\n", marks[e.Level], e.Started.Local().Format("2006-01-02 15:04:05"), e.Check, end, e.Message)
	if len(e.Writers) > 0 {
		names := make([]string, len(e.Writers))
		for i, writer := range e.Writers {
			names[i] = fmt.Sprintf("%s (%s)", check.Clean(writer.Name), check.Bytes(writer.Bytes))
		}
		fmt.Fprintln(w, "    written by", strings.Join(names, ", "))
	}
	if e.Ended != nil && e.Space != nil && e.Space.Consumed() > 0 {
		fmt.Fprintf(w, "    took %s and gave back %.0f%%\n", check.Bytes(e.Space.Consumed()), e.Space.Returned()*100)
	}
}
