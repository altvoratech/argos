package probe

import (
	"strings"
	"testing"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
)

const gb = 1_000_000_000

func testDisk() *disk {
	return newDisk(config.Disk{
		Name: "root", Path: "/", Every: config.Duration{Duration: 2 * time.Second}, UsedWarn: 90, UsedCrit: 95,
		FillsWarn: config.Duration{Duration: 5 * time.Minute}, FillsCrit: config.Duration{Duration: time.Minute},
	})
}

// feed replays free space every two seconds, as watch would see it.
func feed(d *disk, free, perSecond float64, seconds int) check.Result {
	start := time.Now()
	var r check.Result
	for s := 0; s <= seconds; s += 2 {
		available := uint64(max(free-perSecond*float64(s), 0))
		d.record(sample{start.Add(time.Duration(s) * time.Second), available})
		r = d.evaluate(usage{used: 234*gb - available, available: available})
	}
	return r
}

// The incident that motivated the trend: a core dump at 170 MB/s with 32 GB free. A check
// of the percentage every 30 minutes missed it 10 times out of 12.
func TestDiskSeesACoreDumpWithinSeconds(t *testing.T) {
	r := feed(testDisk(), 32*gb, 170e6, 6)
	if r.Level != check.Warning || !strings.Contains(r.Message, "170 MB/s") {
		t.Fatalf("%s %q", r.Level, r.Message)
	}
	if r := feed(testDisk(), 32*gb, 170e6, 140); r.Level != check.Critical {
		t.Fatalf("one minute from full: %s %q", r.Level, r.Message)
	}
}

func TestDiskIgnoresWritesThatFit(t *testing.T) {
	if r := feed(testDisk(), 200*gb, 170e6, 60); r.Level != check.OK {
		t.Errorf("200 GB free: %s %q", r.Level, r.Message)
	}
	if r := feed(testDisk(), 32*gb, 0, 60); r.Level != check.OK {
		t.Errorf("a database that rewrites its own files: %s %q", r.Level, r.Message)
	}
	// Two samples close together are not a trend.
	if r := feed(testDisk(), 32*gb, 400e6, 2); r.Level != check.OK {
		t.Errorf("one file: %s %q", r.Level, r.Message)
	}
}

func TestDiskFullWithoutTrend(t *testing.T) {
	d := testDisk()
	d.record(sample{time.Now(), 0})
	if r := d.evaluate(usage{used: 234 * gb}); r.Level != check.Critical {
		t.Errorf("full disk: %s", r.Level)
	}
	if r := d.evaluate(usage{used: gb, available: gb, inodes: 100, inodesInUse: 99}); r.Level != check.Critical || !strings.Contains(r.Message, "inodes") {
		t.Errorf("no inodes left: %s %q", r.Level, r.Message)
	}
}

func TestDiskCannotMeasureIsNotHealthy(t *testing.T) {
	d := testDisk()
	d.Path = "/nonexistent"
	if r := d.Check(t.Context()); r.Level != check.Unknown {
		t.Errorf("level = %s", r.Level)
	}
}
