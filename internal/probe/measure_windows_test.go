package probe

import (
	"path/filepath"
	"testing"

	"github.com/altvoratech/argos/internal/check"
)

func TestWindowsDisk(t *testing.T) {
	d := testDisk()
	d.Path = t.TempDir()
	r := d.Check(t.Context())
	if r.Level == check.Unknown || r.Space == nil || r.Metrics["used_percent"] < 0 || r.Metrics["used_percent"] > 100 {
		t.Fatalf("cannot read the temporary volume: %+v", r)
	}
	d.Path = filepath.Join(d.Path, "missing")
	if r := d.Check(t.Context()); r.Level != check.Unknown || r.Space != nil {
		t.Fatalf("missing directory reported disk space: %+v", r)
	}
}
