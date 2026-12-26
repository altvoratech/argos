// Package probe has the sensors: HTTP, Postgres, job tables and disks. They only read.
package probe

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
)

// Scheduled is a sensor and how often watch runs it.
type Scheduled struct {
	check.Sensor
	Every time.Duration
}

// Names lists the checks of a configuration in the order of the report.
func Names(c *config.Config) []string {
	var names []string
	for _, d := range c.Disk {
		names = append(names, "disk/"+d.Name)
	}
	for _, h := range c.HTTP {
		names = append(names, "http/"+h.Name)
	}
	for _, p := range c.Postgres {
		names = append(names, "postgres/"+p.Name)
	}
	for _, j := range c.Jobs {
		names = append(names, "jobs/"+j.Name)
	}
	return names
}

// Build creates the sensors that want accepts and reads the variables they need.
func Build(c *config.Config, want func(string) bool) ([]Scheduled, error) {
	var sensors []Scheduled
	var problems []error
	add := func(name string, every time.Duration, build func() (check.Sensor, error)) {
		if !want(name) {
			return
		}
		s, err := build()
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", name, err))
			return
		}
		sensors = append(sensors, Scheduled{s, every})
	}
	for _, d := range c.Disk {
		add("disk/"+d.Name, d.Every.Duration, func() (check.Sensor, error) { return newDisk(d), nil })
	}
	for _, h := range c.HTTP {
		add("http/"+h.Name, h.Every.Duration, func() (check.Sensor, error) { return newHTTP(h) })
	}
	for _, p := range c.Postgres {
		add("postgres/"+p.Name, p.Every.Duration, func() (check.Sensor, error) {
			url, err := config.Env(p.URLEnv)
			return &postgres{p, url}, err
		})
	}
	for _, j := range c.Jobs {
		add("jobs/"+j.Name, j.Every.Duration, func() (check.Sensor, error) {
			url, err := config.Env(j.URLEnv)
			return &jobs{j, url}, err
		})
	}
	return sensors, errors.Join(problems...)
}

// wait sleeps unless the context ends first.
func wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
