// Package config reads argos.toml, which says what a project wants watched.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/altvoratech/argos/internal/glob"
)

// FileName is the configuration looked up in the project.
const FileName = "argos.toml"

// Duration is a time span written with its unit, such as "30s".
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalText(text []byte) error {
	v, err := time.ParseDuration(string(text))
	if err != nil || v < 0 {
		return fmt.Errorf("invalid duration %q: use a number and a unit, such as \"30s\" or \"5m\"", text)
	}
	d.Duration = v
	return nil
}

// Size is an amount of bytes written with its unit, such as "10GB".
type Size uint64

var sizePattern = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?) ?([KMGT]i?)?B$`)

func (s *Size) UnmarshalText(text []byte) error {
	m := sizePattern.FindStringSubmatch(string(text))
	if m == nil {
		return fmt.Errorf("invalid size %q: use a number and a unit, such as \"10GB\" or \"512MiB\"", text)
	}
	value, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return err
	}
	base := 1000.0
	if strings.HasSuffix(m[2], "i") {
		base = 1024
	}
	if m[2] != "" {
		for range strings.IndexByte("KMGT", m[2][0]) + 1 {
			value *= base
		}
	}
	*s = Size(value)
	return nil
}

// Config is a validated argos.toml with its defaults filled in.
type Config struct {
	Path     string     `toml:"-"`
	Version  int        `toml:"version"`
	Name     string     `toml:"name"`
	Notify   Notify     `toml:"notify"`
	HTTP     []HTTP     `toml:"http"`
	Postgres []Postgres `toml:"postgres"`
	Jobs     []Jobs     `toml:"jobs"`
	Disk     []Disk     `toml:"disk"`
	Verify   *Verify    `toml:"verify"`
	Area     []Area     `toml:"area"`
	Guard    *Guard     `toml:"guard"`
	Judge    Judge      `toml:"judge"`
}

// Notify says where alerts go.
type Notify struct {
	Desktop    bool     `toml:"desktop"`
	WebhookEnv string   `toml:"webhook_env"`
	Format     string   `toml:"format"`
	Repeat     Duration `toml:"repeat"`
}

// HTTP checks that a service answers.
type HTTP struct {
	Name     string   `toml:"name"`
	Every    Duration `toml:"every"`
	URL      string   `toml:"url"`
	URLEnv   string   `toml:"url_env"`
	Status   int      `toml:"status"`
	Timeout  Duration `toml:"timeout"`
	Attempts int      `toml:"attempts"`
	Slow     Duration `toml:"slow"`
}

// Postgres checks connections, transactions, locks and size of a database.
type Postgres struct {
	Name              string   `toml:"name"`
	Every             Duration `toml:"every"`
	URLEnv            string   `toml:"url_env"`
	MaxConnections    int      `toml:"max_connections"`
	UsedWarn          float64  `toml:"used_warn"`
	UsedCrit          float64  `toml:"used_crit"`
	IdleInTransaction Duration `toml:"idle_in_transaction"`
	LongQuery         Duration `toml:"long_query"`
	LockWait          Duration `toml:"lock_wait"`
	SizeLimit         Size     `toml:"size_limit"`
}

// Jobs checks a table that works as a queue or as a log of runs.
type Jobs struct {
	Name         string   `toml:"name"`
	Every        Duration `toml:"every"`
	URLEnv       string   `toml:"url_env"`
	Table        string   `toml:"table"`
	Kind         string   `toml:"kind"`
	Status       string   `toml:"status"`
	StartedAt    string   `toml:"started_at"`
	FinishedAt   string   `toml:"finished_at"`
	Running      []string `toml:"running"`
	Failed       []string `toml:"failed"`
	Succeeded    []string `toml:"succeeded"`
	Ignore       []string `toml:"ignore"`
	StuckWarn    Duration `toml:"stuck_warn"`
	StuckCrit    Duration `toml:"stuck_crit"`
	FailuresWarn int      `toml:"failures_warn"`
	FailuresCrit int      `toml:"failures_crit"`
	Lookback     Duration `toml:"lookback"`
}

// Disk checks how full a filesystem is and, in watch, how fast it fills up.
type Disk struct {
	Name      string   `toml:"name"`
	Every     Duration `toml:"every"`
	Path      string   `toml:"path"`
	UsedWarn  float64  `toml:"used_warn"`
	UsedCrit  float64  `toml:"used_crit"`
	FillsWarn Duration `toml:"fills_warn"`
	FillsCrit Duration `toml:"fills_crit"`
}

// UserDir keeps the XDG layout used by Argos and OpenCode on Windows.
func UserDir() (string, error) {
	if filepath.Separator != '\\' {
		return os.UserConfigDir()
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		if !filepath.IsAbs(dir) {
			return "", errors.New("XDG_CONFIG_HOME must be absolute")
		}
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config"), nil
}

// Find returns the configuration of the project that contains dir or, failing that, the
// user's own. The search goes up to the root of the Git repository.
func Find(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		file := filepath.Join(dir, FileName)
		if _, err := os.Stat(file); err == nil {
			return file, nil
		}
		_, git := os.Stat(filepath.Join(dir, ".git"))
		parent := filepath.Dir(dir)
		if git == nil || parent == dir {
			break
		}
		dir = parent
	}
	if home, err := UserDir(); err == nil {
		file := filepath.Join(home, "argos", FileName)
		if _, err := os.Stat(file); err == nil {
			return file, nil
		}
	}
	return "", fmt.Errorf("no %s found here or in the project above. Create one with: argos init", FileName)
}

// Load reads and validates a file. Unknown keys are errors: a typo in a limit must not
// leave a target silently unwatched.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parse(path, f)
}

// Parse validates a configuration in memory, using path for errors and defaults.
func Parse(path string, data []byte) (*Config, error) {
	return parse(path, bytes.NewReader(data))
}

func parse(path string, r io.Reader) (*Config, error) {
	c, err := decode(path, r)
	if err != nil {
		return nil, err
	}
	if err := c.complete(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func decode(path string, r io.Reader) (*Config, error) {
	var c Config
	meta, err := toml.NewDecoder(r).Decode(&c)
	if err != nil {
		var parse toml.ParseError
		if errors.As(err, &parse) {
			return nil, fmt.Errorf("%s:%d: %s", path, parse.Position.Line, parse.Message)
		}
		return nil, err
	}
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		keys := make([]string, len(unknown))
		for i, k := range unknown {
			keys[i] = k.String()
		}
		hint := ""
		for _, k := range keys {
			if k == "postgres.url" || k == "jobs.url" {
				hint = ". Database addresses hold passwords: use url_env with the name of the variable"
			}
		}
		return nil, fmt.Errorf("%s: unknown keys: %s%s", path, strings.Join(keys, ", "), hint)
	}
	c.Path = path
	if !meta.IsDefined("notify", "repeat") {
		c.Notify.Repeat.Duration = 6 * time.Hour
	}
	return &c, nil
}

func duration(d *Duration, def time.Duration) {
	if d.Duration == 0 {
		d.Duration = def
	}
}

func number[T int | float64](n *T, def T) {
	if *n == 0 {
		*n = def
	}
}

var (
	namePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	identPattern = regexp.MustCompile(`^[^.\x00]+(\.[^.\x00]+)?$`)
)

func (c *Config) complete() error {
	if c.Version != 1 {
		return errors.New("version must be 1")
	}
	if c.Name == "" {
		c.Name = filepath.Base(filepath.Dir(c.Path))
	}
	if c.Notify.Format == "" {
		c.Notify.Format = "json"
	}
	var problems []string
	fail := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	if f := c.Notify.Format; f != "json" && f != "slack" && f != "discord" {
		fail("notify.format must be json, slack or discord")
	}

	seen := map[string]bool{}
	// A name identifies the check in history, so it must be unique within its kind.
	common := func(kind string, i int, name *string, every *Duration, def, min time.Duration) string {
		if *name == "" {
			*name = "main"
		}
		at := kind + "/" + *name
		if !namePattern.MatchString(*name) {
			fail("%s #%d: name may only have letters, digits, dot, dash and underscore", kind, i+1)
		}
		if seen[at] {
			fail("%s: repeated name. Give each [[%s]] its own name", at, kind)
		}
		seen[at] = true
		duration(every, def)
		if every.Duration < min {
			fail("%s: every must be at least %s", at, min)
		}
		return at
	}
	percent := func(at string, warn, crit *float64, w, k float64) {
		number(warn, w)
		number(crit, k)
		if *warn < 0 || *crit > 100 || *warn > *crit {
			fail("%s: used_warn and used_crit are percentages, with used_warn not above used_crit", at)
		}
	}

	for i := range c.HTTP {
		h := &c.HTTP[i]
		at := common("http", i, &h.Name, &h.Every, time.Minute, time.Second)
		if (h.URL == "") == (h.URLEnv == "") {
			fail("%s: set url or url_env", at)
		}
		if h.URL != "" {
			if err := CheckURL(h.URL); err != nil {
				fail("%s: %v", at, err)
			}
		}
		duration(&h.Timeout, 5*time.Second)
		number(&h.Attempts, 3)
		if h.Attempts < 1 {
			fail("%s: attempts must be at least 1", at)
		}
		if h.Status != 0 && (h.Status < 100 || h.Status > 599) {
			fail("%s: status must be an HTTP status, such as 200", at)
		}
	}
	for i := range c.Postgres {
		p := &c.Postgres[i]
		at := common("postgres", i, &p.Name, &p.Every, 10*time.Minute, 5*time.Second)
		if p.URLEnv == "" {
			fail("%s: set url_env with the name of the variable that holds the address", at)
		}
		if p.MaxConnections < 0 {
			fail("%s: max_connections cannot be negative", at)
		}
		percent(at, &p.UsedWarn, &p.UsedCrit, 80, 90)
		duration(&p.IdleInTransaction, time.Minute)
		duration(&p.LongQuery, 5*time.Minute)
		duration(&p.LockWait, 30*time.Second)
	}
	for i := range c.Jobs {
		j := &c.Jobs[i]
		at := common("jobs", i, &j.Name, &j.Every, 10*time.Minute, 5*time.Second)
		if j.URLEnv == "" {
			fail("%s: set url_env with the name of the variable that holds the address", at)
		}
		if !identPattern.MatchString(j.Table) {
			fail("%s: set table, such as \"job_runs\" or \"public.job_runs\"", at)
		}
		if j.Status == "" {
			j.Status = "status"
		}
		if j.StartedAt == "" {
			j.StartedAt = "started_at"
		}
		if len(j.Running) == 0 {
			j.Running = []string{"running"}
		}
		if len(j.Failed) == 0 {
			j.Failed = []string{"failed"}
		}
		if len(j.Succeeded) == 0 {
			j.Succeeded = []string{"completed"}
		}
		duration(&j.StuckWarn, 10*time.Minute)
		duration(&j.StuckCrit, 2*j.StuckWarn.Duration)
		number(&j.FailuresWarn, 2)
		number(&j.FailuresCrit, 3)
		duration(&j.Lookback, 6*time.Hour)
		if j.StuckWarn.Duration > j.StuckCrit.Duration || j.FailuresWarn < 1 || j.FailuresWarn > j.FailuresCrit {
			fail("%s: the warning limits must not be above the critical ones", at)
		}
	}
	for i := range c.Disk {
		d := &c.Disk[i]
		at := common("disk", i, &d.Name, &d.Every, 2*time.Second, time.Second)
		if !filepath.IsAbs(d.Path) {
			fail("%s: path must be absolute, such as \"/\"", at)
		}
		percent(at, &d.UsedWarn, &d.UsedCrit, 85, 95)
		duration(&d.FillsWarn, 5*time.Minute)
		duration(&d.FillsCrit, time.Minute)
		if d.FillsWarn.Duration < d.FillsCrit.Duration {
			fail("%s: fills_warn must not be below fills_crit", at)
		}
	}
	areas := map[string]bool{}
	for i := range c.Area {
		a := &c.Area[i]
		if !namePattern.MatchString(a.Name) || areas[a.Name] || len(a.Files) == 0 {
			fail("area #%d: set files and a name of its own, with letters, digits, dot, dash and underscore", i+1)
		}
		areas[a.Name] = true
		var err error
		if a.FileSet, err = glob.Compile(a.Files); err != nil {
			fail("area/%s: files: %v", a.Name, err)
		}
	}
	if c.Guard != nil {
		c.Guard.complete(fail)
	}
	if c.Verify != nil {
		c.Verify.complete(fail)
	} else if len(seen) == 0 && c.Guard == nil {
		fail("nothing to do. Add [[disk]], [[http]], [[postgres]], [[jobs]], [verify] or [guard]")
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n  "))
	}
	return nil
}

// CheckURL accepts absolute http and https addresses. It does not repeat the address,
// which may carry a token.
func CheckURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("the address must start with http:// or https://")
	}
	return nil
}

// Env reads a variable that the configuration refers to.
func Env(name string) (string, error) {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("the variable %s is not set", name)
}
