// Package episode turns a stream of results into episodes: when a problem started, how bad
// it got, who was involved and how it ended. It decides when an alert is due.
package episode

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/altvoratech/argos/internal/check"
)

// retryDelay spaces out attempts to deliver an alert that failed.
const retryDelay = time.Minute

// Episode is a problem from its first bad result until the target is healthy again.
type Episode struct {
	Check   string      `json:"check"`
	Level   check.Level `json:"level"` // The worst it reached.
	Message string      `json:"message"`
	Started time.Time   `json:"started"`
	Ended   *time.Time  `json:"ended,omitempty"`

	Space   *Space         `json:"space,omitempty"`
	Writers []check.Writer `json:"writers,omitempty"`

	// Notified is the last level that reached someone, or empty.
	Notified   check.Level `json:"notified,omitempty"`
	NotifiedAt time.Time   `json:"notified_at,omitzero"`
	HealthyAt  *time.Time  `json:"healthy_since,omitempty"`
	retryAt    time.Time
}

// Space tells how much of a disk an episode took and gave back.
type Space struct {
	Before uint64 `json:"before"`
	Lowest uint64 `json:"lowest"`
	After  uint64 `json:"after"`
}

// Consumed is the space lost at the worst moment.
func (s Space) Consumed() uint64 { return s.Before - min(s.Lowest, s.Before) }

// Returned is how much of the consumed space came back, from 0 to 1. A temporary file ends
// near 1; an import into a database, near 0.
func (s Space) Returned() float64 {
	if s.Consumed() == 0 {
		return 0
	}
	return min(float64(s.After-min(s.Lowest, s.After))/float64(s.Consumed()), 1)
}

// Event is why an alert goes out.
type Event string

const (
	Opened    Event = "opened"
	Escalated Event = "escalated"
	Reminder  Event = "reminder"
	Recovered Event = "recovered"
)

// Alert is what a person or a webhook receives.
type Alert struct {
	Project string      `json:"project"`
	Event   Event       `json:"event"`
	Check   string      `json:"check"`
	Level   check.Level `json:"level"`
	Text    string      `json:"text"`
	Episode Episode     `json:"episode"`
}

// Tracker follows the episodes of one project.
type Tracker struct {
	Project string
	// Settle is how long a target must stay healthy for its episode to end.
	Settle time.Duration
	// Repeat reminds of a problem that is still open. Zero disables it.
	Repeat time.Duration
	Send   func(context.Context, Alert) error

	store *Store
	open  map[string]*Episode
	past  []Episode
}

// NewTracker loads what the store remembers. Episodes of checks that left the configuration
// are dropped.
func NewTracker(store *Store, checks []string) (*Tracker, error) {
	open, past, err := store.Load()
	if err != nil {
		return nil, err
	}
	maps.DeleteFunc(open, func(name string, _ *Episode) bool { return !slices.Contains(checks, name) })
	return &Tracker{store: store, open: open, past: past}, nil
}

// Observe records a result and sends the alert that it calls for. An error means that an
// alert was not delivered or that the state was not saved; the tracker goes on either way,
// because a full disk must not silence the alert about it.
func (t *Tracker) Observe(ctx context.Context, now time.Time, r check.Result) error {
	e := t.open[r.Name]
	if r.Level == check.OK {
		if e == nil {
			return nil
		}
		return t.healthy(ctx, now, e, r)
	}
	changed := false
	if e == nil {
		e = &Episode{Check: r.Name, Level: r.Level, Message: r.Message, Started: now}
		if r.Space != nil {
			e.Space = &Space{Before: r.Space.Before, Lowest: r.Space.Available, After: r.Space.Available}
		}
		t.open[r.Name] = e
		changed = true
	}
	if e.HealthyAt != nil {
		e.HealthyAt, changed = nil, true
	}
	if r.Level.Rank() > e.Level.Rank() {
		e.Level, changed = r.Level, true
	}
	if r.Level == e.Level {
		e.Message = r.Message
	}
	e.follow(r)

	event := Event("")
	switch {
	case e.Notified == "":
		event = Opened
	case r.Level.Rank() > e.Notified.Rank():
		event = Escalated
	case t.Repeat > 0 && now.Sub(e.NotifiedAt) >= t.Repeat:
		event = Reminder
	}
	var sendErr error
	if event != "" && !now.Before(e.retryAt) {
		if sendErr = t.send(ctx, event, r.Level, e, t.describe(e, r)); sendErr != nil {
			e.retryAt = now.Add(retryDelay)
		} else {
			// Only a delivered alert counts. Otherwise the next result tries again.
			if e.Notified == "" || r.Level.Rank() > e.Notified.Rank() {
				e.Notified = r.Level
			}
			e.NotifiedAt, changed = now, true
		}
	}
	if changed {
		return errors.Join(sendErr, t.store.SaveOpen(t.open))
	}
	return sendErr
}

func (e *Episode) follow(r check.Result) {
	if r.Space != nil && e.Space != nil {
		e.Space.Lowest = min(e.Space.Lowest, r.Space.Available)
		e.Space.After = r.Space.Available
	}
	if len(r.Writers) > 0 {
		e.Writers = r.Writers
	}
}

func (t *Tracker) healthy(ctx context.Context, now time.Time, e *Episode, r check.Result) error {
	e.follow(r)
	if e.HealthyAt == nil {
		e.HealthyAt = &now
		if t.Settle > 0 {
			return t.store.SaveOpen(t.open)
		}
	}
	if now.Sub(*e.HealthyAt) < t.Settle || now.Before(e.retryAt) {
		return nil
	}
	e.Ended = e.HealthyAt
	text := fmt.Sprintf("recovered after %s", check.Duration(e.Ended.Sub(e.Started)))
	if e.Space != nil && e.Space.Consumed() > 0 {
		text += fmt.Sprintf(". It took %s and gave back %.0f%%", check.Bytes(e.Space.Consumed()), e.Space.Returned()*100)
	}
	if e.Notified == "" {
		text += ". It was: " + e.Message
	}
	if err := t.send(ctx, Recovered, check.OK, e, text); err != nil {
		e.Ended, e.retryAt = nil, now.Add(retryDelay)
		return err
	}
	delete(t.open, e.Check)
	t.past = append(t.past, *e)
	return errors.Join(t.store.Append(*e), t.store.SaveOpen(t.open))
}

// describe adds to the message what helps to decide: who is writing and what happened the
// other times.
func (t *Tracker) describe(e *Episode, r check.Result) string {
	text := r.Message
	if len(e.Writers) > 0 {
		names := make([]string, len(e.Writers))
		for i, w := range e.Writers {
			names[i] = fmt.Sprintf("%s (%s)", check.Clean(w.Name), check.Bytes(w.Bytes))
		}
		text += ". Writing now: " + strings.Join(names, ", ")
	}
	if e.Space == nil || len(e.Writers) == 0 {
		return text
	}
	times, largest, returned := 0, uint64(0), 0.0
	for _, p := range t.past {
		if p.Check == e.Check && p.Space != nil && p.Space.Consumed() > 0 &&
			len(p.Writers) > 0 && p.Writers[0].Name == e.Writers[0].Name {
			times++
			largest = max(largest, p.Space.Consumed())
			returned += p.Space.Returned()
		}
	}
	if times == 0 {
		return text
	}
	text += fmt.Sprintf(". %s did this %d times before: it took up to %s and gave back %.0f%%",
		check.Clean(e.Writers[0].Name), times, check.Bytes(largest), returned/float64(times)*100)
	if largest >= e.Space.Before {
		text += ". That does not fit in this disk now"
	}
	return text
}

func (t *Tracker) send(ctx context.Context, event Event, level check.Level, e *Episode, text string) error {
	return t.Send(ctx, Alert{t.Project, event, e.Check, level, text, *e})
}
