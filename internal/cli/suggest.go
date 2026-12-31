package cli

import (
	"errors"
	"flag"
	"fmt"
	"slices"
)

// didYouMean adds the likely command to an error. It only suggests: nothing runs by guess.
func didYouMean(err error, command string) error {
	if command == "" {
		return err
	}
	return fmt.Errorf("%w. Did you mean: %s", err, command)
}

// misplaced finds an option typed without its dashes, such as "init user" for "init --user".
func misplaced(command string, flags *flag.FlagSet, err error) error {
	var status Status
	if err == nil || errors.As(err, &status) || errors.Is(err, flag.ErrHelp) {
		return err
	}
	for _, word := range flags.Args() {
		f := flags.Lookup(word)
		if f == nil {
			continue
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			return didYouMean(err, "argos "+command+" --"+word)
		}
	}
	return err
}

// nearest returns the only word that is one or two mistakes away.
func nearest(typed string, words []string) string {
	best, distance, tied := "", 3, false
	for _, word := range words {
		switch d := mistakes(typed, word); {
		case d*2 >= len(word) || d > distance:
		case d == distance:
			tied = true
		default:
			best, distance, tied = word, d, false
		}
	}
	if tied || distance > 2 {
		return ""
	}
	return best
}

// mistakes counts missing, extra, wrong and swapped letters.
func mistakes(a, b string) int {
	var before, last []int
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		before, last, row = last, row, make([]int, len(b)+1)
		row[0] = i + 1
		for j := range len(b) {
			cost := 1
			if a[i] == b[j] {
				cost = 0
			}
			row[j+1] = slices.Min([]int{last[j+1] + 1, row[j] + 1, last[j] + cost})
			if i > 0 && j > 0 && a[i] == b[j-1] && a[i-1] == b[j] {
				row[j+1] = min(row[j+1], before[j-1]+1)
			}
		}
	}
	return row[len(b)]
}

func scopedLikely(scope, typed string, actions []string) string {
	if likely := nearest(typed, actions); likely != "" {
		return "argos " + scope + " " + likely
	}
	return ""
}
