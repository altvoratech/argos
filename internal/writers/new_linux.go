package writers

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

// New returns a meter for the disk that holds path.
func New(path string) Meter {
	device := deviceOf(path)
	return Meter{read: func() snapshot { return read(os.DirFS("/sys/fs/cgroup"), os.DirFS("/proc"), device) }}
}

// deviceOf returns the number of the whole disk, which is what cgroups account for, or
// empty when the filesystem has no disk of its own, such as btrfs and tmpfs.
func deviceOf(path string) string {
	var st syscall.Stat_t
	if syscall.Stat(path, &st) != nil {
		return ""
	}
	major := (st.Dev>>8)&0xfff | (st.Dev>>32)&^0xfff
	minor := st.Dev&0xff | (st.Dev>>12)&^0xff
	block, err := filepath.EvalSymlinks(fmt.Sprintf("/sys/dev/block/%d:%d", major, minor))
	if err != nil {
		return ""
	}
	if _, err := os.Stat(filepath.Join(block, "partition")); err == nil {
		block = filepath.Dir(block)
	}
	number, err := os.ReadFile(filepath.Join(block, "dev"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(number))
}

// read joins two views. Services are readable by everyone in their cgroups; programs of the
// user's session usually have no I/O accounting there, so they come from /proc.
func read(cgroups, proc fs.FS, device string) snapshot {
	found := snapshot{}
	services(cgroups, device, found)
	programs(proc, found)
	return found
}

func services(cgroups fs.FS, device string, found snapshot) {
	total := map[string]uint64{}
	_ = fs.WalkDir(cgroups, ".", func(dir string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return nil
		}
		if dir == "user.slice" {
			return fs.SkipDir
		}
		if data, err := fs.ReadFile(cgroups, path.Join(dir, "io.stat")); err == nil && dir != "." {
			total[dir] = written(string(data), device)
		}
		return nil
	})
	own := make(map[string]uint64, len(total))
	for dir, bytes := range total {
		own[dir] += bytes
		if parent := path.Dir(dir); parent != "." {
			own[parent] -= bytes // Counters include the children.
		}
	}
	for dir, bytes := range own {
		// A slice only holds services. What it has of its own came from those that ended,
		// which the meter already remembers.
		if strings.HasSuffix(dir, ".slice") {
			continue
		}
		if bytes > 0 && bytes <= total[dir] {
			found["service:"+dir] = source{serviceName(path.Base(dir)), bytes}
		}
	}
}

// written adds up the bytes of one device or, without a device, of all of them.
func written(stat, device string) uint64 {
	var sum uint64
	for line := range strings.Lines(stat) {
		fields := strings.Fields(line)
		if len(fields) == 0 || device != "" && fields[0] != device {
			continue
		}
		for _, f := range fields[1:] {
			if value, ok := strings.CutPrefix(f, "wbytes="); ok {
				n, _ := strconv.ParseUint(value, 10, 64)
				sum += n
			}
		}
	}
	return sum
}

var container = regexp.MustCompile(`^(docker|libpod|cri-containerd|crio)-([0-9a-f]{12})[0-9a-f]*$`)

// serviceName drops the suffix and the instance, so that repeated runs of
// systemd-coredump@… are recognized as the same service.
func serviceName(unit string) string {
	name := strings.TrimSuffix(strings.TrimSuffix(unit, ".service"), ".scope")
	if m := container.FindStringSubmatch(name); m != nil {
		return "container " + m[2]
	}
	name, _, _ = strings.Cut(name, "@")
	return name
}

func programs(proc fs.FS, found snapshot) {
	entries, _ := fs.ReadDir(proc, ".")
	for _, e := range entries {
		pid := e.Name()
		if pid[0] < '0' || pid[0] > '9' {
			continue
		}
		io, err := fs.ReadFile(proc, pid+"/io") // Denied for processes of other users.
		if err != nil {
			continue
		}
		var bytes uint64
		for line := range strings.Lines(string(io)) {
			if value, ok := strings.CutPrefix(line, "write_bytes: "); ok {
				bytes, _ = strconv.ParseUint(strings.TrimSpace(value), 10, 64)
			}
		}
		if bytes == 0 {
			continue
		}
		// Processes of services were already counted by their cgroup.
		group, err := fs.ReadFile(proc, pid+"/cgroup")
		if err != nil || strings.Contains(string(group), "::/system.slice/") {
			continue
		}
		// Only the name: a command line may hold passwords.
		name, err := fs.ReadFile(proc, pid+"/comm")
		if err != nil {
			continue
		}
		found["process:"+pid] = source{strings.TrimSpace(string(name)), bytes}
	}
}
