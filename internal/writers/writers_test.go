//go:build linux

package writers

import (
	"fmt"
	"testing"
	"testing/fstest"
	"time"

	"github.com/altvoratech/argos/internal/check"
)

const mb = 1 << 20

func files(content map[string]string) fstest.MapFS {
	m := fstest.MapFS{}
	for name, text := range content {
		m[name] = &fstest.MapFile{Data: []byte(text)}
	}
	return m
}

func process(m map[string]string, pid int, name, cgroup string, bytes int) {
	m[fmt.Sprintf("%d/comm", pid)] = name + "\n"
	m[fmt.Sprintf("%d/cgroup", pid)] = "0::" + cgroup + "\n"
	m[fmt.Sprintf("%d/io", pid)] = fmt.Sprintf("rchar: 9\nwrite_bytes: %d\ncancelled_write_bytes: 0\n", bytes)
}

func TestTopNamesTheServiceBehindACoreDump(t *testing.T) {
	const dump = "system.slice/system-systemd\\x2dcoredump.slice/systemd-coredump@1-23.service/io.stat"
	stat := func(n int) string {
		return fmt.Sprintf("8:32 rbytes=1 wbytes=%d rios=1 wios=1\n7:0 rbytes=1 wbytes=999999999999 rios=1 wios=1\n", n)
	}
	cgroups := map[string]string{
		"system.slice/io.stat":                               stat(100 * mb),
		"system.slice/docker.service/io.stat":                stat(100 * mb),
		"user.slice/io.stat":                                 stat(900 * mb),
		"system.slice/docker-0123456789abcdef.scope/io.stat": stat(0),
	}
	proc := map[string]string{}
	process(proc, 10, "browser", "/user.slice/user-1000.slice/app.scope", 500*mb)
	process(proc, 11, "dockerd", "/system.slice/docker.service", 100*mb)
	m := Meter{read: func() snapshot { return read(files(cgroups), files(proc), "8:32") }}

	start := time.Now()
	m.Refresh(start, time.Minute)
	m.Hold(start)
	cgroups[dump] = stat(3000 * mb)
	cgroups["system.slice/io.stat"] = stat(3100 * mb)
	process(proc, 10, "browser", "/user.slice/user-1000.slice/app.scope", 520*mb)
	process(proc, 11, "dockerd", "/system.slice/docker.service", 100*mb)
	want := []check.Writer{{Name: "systemd-coredump", Bytes: 3000 * mb}, {Name: "browser", Bytes: 20 * mb}}
	assertTop(t, m.Top(start, 3), want)

	// The service is gone, and its bytes moved to the slice. It is still the author.
	delete(cgroups, dump)
	assertTop(t, m.Top(start.Add(time.Second), 3), want)
}

func TestTopHandlesReusedProcessNumbers(t *testing.T) {
	proc := map[string]string{}
	process(proc, 10, "old", "/user.slice/a", 900*mb)
	m := Meter{read: func() snapshot { return read(files(nil), files(proc), "") }}
	now := time.Now()
	m.Hold(now)
	process(proc, 10, "new", "/user.slice/a", 5*mb)
	assertTop(t, m.Top(now, 3), []check.Writer{{Name: "new", Bytes: 5 * mb}})
}

func assertTop(t *testing.T, got, want []check.Writer) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("top = %v, want %v", got, want)
	}
}
