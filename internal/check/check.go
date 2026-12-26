// Package check describes what a sensor found.
package check

import (
	"context"
	"fmt"
	"strings"
	"unicode"
)

// Level is the verdict of a check. Unknown means that the measurement failed, so nothing
// can be said about the target. It is never treated as healthy.
type Level string

const (
	OK       Level = "ok"
	Warning  Level = "warning"
	Unknown  Level = "unknown"
	Critical Level = "critical"
)

// Rank orders levels by urgency.
func (l Level) Rank() int {
	switch l {
	case Critical:
		return 3
	case Unknown:
		return 2
	case Warning:
		return 1
	}
	return 0
}

// ExitCode follows the convention of monitoring plugins: 0 ok, 1 warning, 2 critical, 3 unknown.
func (l Level) ExitCode() int {
	switch l {
	case OK:
		return 0
	case Warning:
		return 1
	case Critical:
		return 2
	}
	return 3
}

// Writer is a program or service and how much it wrote to a disk during an episode.
type Writer struct {
	Name  string `json:"name"`
	Bytes uint64 `json:"bytes"`
}

// Space is the free space of a filesystem. Before is the highest value seen just before now.
type Space struct {
	Available uint64 `json:"available"`
	Before    uint64 `json:"before"`
}

// Result is the outcome of one check.
type Result struct {
	Name    string             `json:"name"`
	Level   Level              `json:"level"`
	Message string             `json:"message"`
	Metrics map[string]float64 `json:"metrics,omitempty"`
	Space   *Space             `json:"space,omitempty"`
	Writers []Writer           `json:"writers,omitempty"`
}

// New starts a result with nothing wrong.
func New(name string) Result {
	return Result{Name: name, Level: OK, Metrics: map[string]float64{}}
}

// Report adds a problem. The result keeps the most urgent level.
func (r *Result) Report(level Level, format string, args ...any) {
	if level.Rank() > r.Level.Rank() {
		r.Level = level
	}
	if r.Message != "" {
		r.Message += "; "
	}
	r.Message += Clean(fmt.Sprintf(format, args...))
}

// Clean drops control characters: job names and server errors reach terminals and chats.
func Clean(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

// Worst returns the most urgent level.
func Worst(results []Result) Level {
	worst := OK
	for _, r := range results {
		if r.Level.Rank() > worst.Rank() {
			worst = r.Level
		}
	}
	return worst
}

// Sensor measures one target.
type Sensor interface {
	Name() string
	Check(context.Context) Result
}
