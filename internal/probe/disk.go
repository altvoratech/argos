package probe

import (
	"context"
	"fmt"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/writers"
)

// baselineAge is how old the reference of who wrote what may get. The kernel charges
// services for writes with some delay, so the reference must predate the problem.
const baselineAge = 30 * time.Second

type usage struct {
	used, available     uint64
	inodes, inodesInUse uint64
}

type sample struct {
	at        time.Time
	available uint64
}

type disk struct {
	config.Disk
	window  time.Duration
	samples []sample
	meter   writers.Meter
	alarmed bool
}

func newDisk(d config.Disk) *disk {
	return &disk{Disk: d, window: max(10*time.Second, 5*d.Every.Duration), meter: writers.New(d.Path)}
}

func (d *disk) Name() string { return "disk/" + d.Disk.Name }

func (d *disk) Check(context.Context) check.Result {
	now := time.Now()
	u, err := measure(d.Path)
	if err != nil {
		r := check.New(d.Name())
		r.Report(check.Unknown, "cannot measure %s: %v", d.Path, err)
		return r
	}
	d.record(sample{now, u.available})
	r := d.evaluate(u)
	if r.Level == check.OK {
		// The first check keeps a reference, and only watch comes back to compare.
		d.meter.Refresh(now, baselineAge)
		d.alarmed = false
		return r
	}
	if !d.alarmed {
		d.alarmed = true
		d.meter.Hold(now)
	}
	r.Writers = d.meter.Top(now, 3)
	return r
}

// record keeps the samples of the window, plus one before it as the starting point.
func (d *disk) record(s sample) {
	d.samples = append(d.samples, s)
	for len(d.samples) > 2 && s.at.Sub(d.samples[1].at) >= d.window {
		d.samples = d.samples[1:]
	}
}

func (d *disk) evaluate(u usage) check.Result {
	r := check.New(d.Name())
	used := 100.0
	if total := u.used + u.available; total > 0 {
		used = float64(u.used) / float64(total) * 100
	}
	r.Metrics["used_percent"] = used
	r.Metrics["available_bytes"] = float64(u.available)
	r.Space = &check.Space{Available: u.available}
	for _, s := range d.samples {
		r.Space.Before = max(r.Space.Before, s.available)
	}
	summary := fmt.Sprintf("%s is %.0f%% full, %s free", d.Path, used, check.Bytes(u.available))

	left, rate := d.fillsIn()
	if rate > 0 {
		r.Metrics["bytes_per_second"] = rate
	}
	switch {
	case left > 0 && left <= d.FillsCrit.Duration:
		r.Report(check.Critical, "%s will be full in %s: losing %s/s, %s free", d.Path, check.Duration(left), check.Bytes(uint64(rate)), check.Bytes(u.available))
	case left > 0 && left <= d.FillsWarn.Duration:
		r.Report(check.Warning, "%s will be full in %s: losing %s/s, %s free", d.Path, check.Duration(left), check.Bytes(uint64(rate)), check.Bytes(u.available))
	}
	if used >= d.UsedCrit {
		r.Report(check.Critical, "%s", summary)
	} else if used >= d.UsedWarn {
		r.Report(check.Warning, "%s", summary)
	}
	if u.inodes > 0 {
		inodes := float64(u.inodesInUse) / float64(u.inodes) * 100
		if inodes >= d.UsedCrit {
			r.Report(check.Critical, "%s has used %.0f%% of its inodes", d.Path, inodes)
		} else if inodes >= d.UsedWarn {
			r.Report(check.Warning, "%s has used %.0f%% of its inodes", d.Path, inodes)
		}
	}
	if r.Message == "" {
		r.Message = summary
	}
	return r
}

// fillsIn projects when the space ends from how fast it fell within the window. It needs
// half of the window, so that one large file does not look like a trend.
func (d *disk) fillsIn() (left time.Duration, rate float64) {
	first, last := d.samples[0], d.samples[len(d.samples)-1]
	elapsed := last.at.Sub(first.at)
	if elapsed < d.window/2 || last.available >= first.available {
		return 0, 0
	}
	rate = float64(first.available-last.available) / elapsed.Seconds()
	seconds := float64(last.available) / rate
	// Beyond a day, the projection is meaningless and could overflow.
	if seconds > 86400 {
		return 0, rate
	}
	return max(time.Duration(seconds*float64(time.Second)), time.Millisecond), rate
}
