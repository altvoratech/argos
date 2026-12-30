package episode

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/altvoratech/argos/internal/check"
)

const gb = 1_000_000_000

type world struct {
	t    *testing.T
	dir  string
	now  time.Time
	sent []Alert
	fail error
	*Tracker
	store *Store
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, dir: t.TempDir(), now: time.Now()}
	w.restart()
	t.Cleanup(func() { w.store.Close() })
	return w
}

// restart reloads everything from disk, as a new process would.
func (w *world) restart() {
	w.t.Helper()
	if w.store != nil {
		w.store.Close()
	}
	store, err := Open(w.dir)
	if err != nil {
		w.t.Fatal(err)
	}
	tracker, err := NewTracker(store, []string{"disk/root", "http/api"})
	if err != nil {
		w.t.Fatal(err)
	}
	tracker.Settle, tracker.Repeat = 30*time.Second, 6*time.Hour
	tracker.Send = func(_ context.Context, a Alert) error {
		if w.fail != nil {
			return w.fail
		}
		w.sent = append(w.sent, a)
		return nil
	}
	w.store, w.Tracker = store, tracker
}

func (w *world) see(after time.Duration, level check.Level, change ...func(*check.Result)) error {
	w.now = w.now.Add(after)
	r := check.Result{Name: "disk/root", Level: level, Message: "message " + string(level)}
	for _, c := range change {
		c(&r)
	}
	return w.Observe(w.t.Context(), w.now, r)
}

func (w *world) expect(events ...Event) {
	w.t.Helper()
	var got []Event
	for _, a := range w.sent {
		got = append(got, a.Event)
	}
	if !slices.Equal(got, events) {
		w.t.Fatalf("alerts = %v, want %v", got, events)
	}
}

func TestOneAlertPerProblem(t *testing.T) {
	w := newWorld(t)
	w.see(0, check.OK)
	w.see(time.Second, check.Warning)
	w.see(time.Second, check.Warning)
	w.see(time.Second, check.Critical)
	w.see(time.Second, check.Warning)
	w.see(time.Second, check.Critical)
	w.expect(Opened, Escalated)
	w.restart() // Cron starts a new process each time.
	w.see(time.Second, check.Critical)
	w.expect(Opened, Escalated)
	w.see(6*time.Hour, check.Critical)
	w.expect(Opened, Escalated, Reminder)
}

func TestFlappingStaysInOneEpisode(t *testing.T) {
	w := newWorld(t)
	w.see(0, check.Warning)
	for range 10 {
		w.see(5*time.Second, check.OK)
		w.see(5*time.Second, check.Warning)
	}
	w.expect(Opened)
	w.see(time.Second, check.OK)
	w.see(30*time.Second, check.OK)
	w.expect(Opened, Recovered)
	// Healthy since the first good result, not since it was confirmed.
	if got := w.past[0].Ended.Sub(w.past[0].Started); got != 101*time.Second {
		t.Errorf("lasted %s", got)
	}
}

// Guardian switched things off, failed to record the alert, and the next run found nothing
// to say.
func TestAnUndeliveredAlertIsNotForgotten(t *testing.T) {
	w := newWorld(t)
	w.fail = errors.New("no network")
	if err := w.see(0, check.Critical); err == nil {
		t.Fatal("the failure was hidden")
	}
	w.see(time.Second, check.Critical) // Does not insist on every result.
	w.fail = nil
	w.see(time.Second, check.Critical)
	w.expect()
	w.restart()
	w.see(time.Minute, check.Critical)
	w.expect(Opened)

	w.fail = errors.New("no network")
	w.see(time.Second, check.OK)
	if err := w.see(time.Minute, check.OK); err == nil {
		t.Fatal("the failure was hidden")
	}
	w.fail = nil
	w.see(2*time.Minute, check.OK)
	w.expect(Opened, Recovered)
}

func TestAlertsSurviveAFullDisk(t *testing.T) {
	w := newWorld(t)
	// Make the state destination unusable without unlinking the live lock.
	if err := os.Mkdir(filepath.Join(w.dir, openFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := w.see(0, check.Critical); err == nil {
		t.Error("the state was not saved, and nothing said so")
	}
	w.see(time.Second, check.Critical)
	w.expect(Opened)
}

func disk(available, before uint64, writer string) func(*check.Result) {
	return func(r *check.Result) {
		r.Space = &check.Space{Available: available, Before: before}
		if writer != "" {
			r.Writers = []check.Writer{{Name: writer, Bytes: 5 * gb}}
		}
	}
}

func TestRemembersWhatHappenedBefore(t *testing.T) {
	w := newWorld(t)
	w.see(0, check.Warning, disk(30*gb, 32*gb, "systemd-coredump"))
	w.see(time.Minute, check.Critical, disk(0, 1*gb, "systemd-coredump"))
	w.see(time.Minute, check.OK, disk(32*gb, 32*gb, ""))
	w.see(time.Minute, check.OK, disk(32*gb, 32*gb, ""))
	if text := w.sent[len(w.sent)-1].Text; !strings.Contains(text, "took 32 GB and gave back 100%") {
		t.Errorf("recovery = %q", text)
	}
	w.restart()
	w.sent = nil
	w.see(time.Hour, check.Warning, disk(29*gb, 31*gb, "systemd-coredump"))
	if text := w.sent[0].Text; !strings.Contains(text, "1 times before: it took up to 32 GB and gave back 100%") || !strings.Contains(text, "does not fit") {
		t.Errorf("second time = %q", text)
	}
	w.see(time.Minute, check.OK, disk(200*gb, 200*gb, ""))
	w.see(time.Minute, check.OK, disk(200*gb, 200*gb, ""))
	w.sent = nil
	w.see(time.Hour, check.Warning, disk(198*gb, 200*gb, "systemd-coredump"))
	if text := w.sent[0].Text; strings.Contains(text, "does not fit") {
		t.Errorf("with room = %q", text)
	}
	w.see(time.Minute, check.OK, disk(200*gb, 200*gb, ""))
	w.see(time.Minute, check.OK, disk(200*gb, 200*gb, ""))
	w.sent = nil
	w.see(time.Hour, check.Warning, disk(30*gb, 32*gb, "postgres"))
	if text := w.sent[0].Text; strings.Contains(text, "before") {
		t.Errorf("another program = %q", text)
	}
}

func TestDamagedFiles(t *testing.T) {
	w := newWorld(t)
	w.see(0, check.Warning)
	w.see(time.Second, check.OK)
	w.see(time.Minute, check.OK)
	history := filepath.Join(w.dir, historyFile)
	f, _ := os.OpenFile(history, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"check":"disk/ro`) // A write cut short.
	f.Close()
	os.WriteFile(filepath.Join(w.dir, openFile), []byte(`{"disk`), 0o600)
	w.restart()
	w.see(time.Minute, check.Warning)
	w.see(time.Second, check.OK)
	w.see(time.Minute, check.OK)
	past, err := History(w.dir)
	if err != nil || len(past) != 2 {
		t.Fatalf("history = %d episodes, %v", len(past), err)
	}
}

func TestOnlyOneWatcher(t *testing.T) {
	w := newWorld(t)
	if _, err := Open(w.dir); err == nil {
		t.Fatal("two processes would send every alert twice")
	}
}
