// Package writers finds out which programs and services are writing to a disk.
package writers

import (
	"cmp"
	"slices"
	"time"

	"github.com/altvoratech/argos/internal/check"
)

// source is one process or service and the bytes it has written since it started.
type source struct {
	name  string
	bytes uint64
}

type snapshot map[string]source

// Meter compares what each source wrote against a reference taken before a problem.
type Meter struct {
	read              func() snapshot
	previous, current snapshot
	takenAt           time.Time
	base              snapshot
	written           map[string]source
	heldAt, scannedAt time.Time
}

// Refresh renews the reference while nothing is wrong. It keeps the one before as well, so
// that a problem is never compared with a reference taken after it started.
func (m *Meter) Refresh(now time.Time, age time.Duration) {
	if m.read == nil {
		return
	}
	m.base, m.written = nil, nil
	if m.current == nil || now.Sub(m.takenAt) >= age {
		m.previous, m.current, m.takenAt = m.current, m.read(), now
	}
}

// Hold fixes the reference for the problem that just started.
func (m *Meter) Hold(now time.Time) {
	if m.read == nil {
		return
	}
	if m.current == nil {
		m.current = m.read()
	}
	m.base = m.previous
	if m.base == nil {
		m.base = m.current
	}
	m.written, m.heldAt, m.scannedAt = map[string]source{}, now, time.Time{}
}

// Top returns who wrote the most since the reference. Sources that ended still count with
// what was last seen of them. A disk may stay full for months, so the scans become rarer as
// the problem gets older.
func (m *Meter) Top(now time.Time, limit int) []check.Writer {
	if m.read == nil {
		return nil
	}
	if now.Sub(m.scannedAt) >= now.Sub(m.heldAt)/10 {
		m.scan()
		m.scannedAt = now
	}
	byName := map[string]uint64{}
	for _, s := range m.written {
		byName[s.name] += s.bytes
	}
	top := make([]check.Writer, 0, len(byName))
	for name, bytes := range byName {
		if bytes >= 1<<20 {
			top = append(top, check.Writer{Name: name, Bytes: bytes})
		}
	}
	slices.SortFunc(top, func(a, b check.Writer) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Name, b.Name))
	})
	return top[:min(limit, len(top))]
}

func (m *Meter) scan() {
	for id, s := range m.read() {
		before := m.base[id].bytes
		if s.bytes < before { // The number of a finished process was reused.
			before = 0
		}
		if delta := s.bytes - before; delta > 0 {
			m.written[id] = source{s.name, delta}
		}
	}
}
