// Package cli parses commands and connects the packages that do the work.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/episode"
	"github.com/altvoratech/argos/internal/notify"
	"github.com/altvoratech/argos/internal/probe"
	"github.com/altvoratech/argos/internal/verify"
)

// Version is set by release builds.
var Version = "dev"

// Status ends the program with the exit code of a level.
type Status check.Level

func (s Status) Error() string { return "worst level: " + string(s) }

// Run executes one command line, without the program name.
func Run(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || len(args) == 1 && args[0] == "help" {
		fmt.Println(usage)
		return nil
	}
	if args[0] == "--version" {
		fmt.Println("argos", Version)
		return nil
	}
	if args[0] == "help" {
		args = []string{args[1], "--help"}
	}
	command, ok := map[string]func(*flag.FlagSet, []string) error{
		"init": runInit, "validate": runValidate, "check": runCheck, "watch": runWatch, "episodes": runEpisodes,
		"verify": runVerify, "impact": runImpact, "context": runContext, "requests": runRequests,
		"guard": runGuard, "allow": runAllow, "readonly": runReadOnly, "connect": runConnect, "judge": runJudge,
	}[args[0]]
	if !ok {
		return fmt.Errorf("unknown command %q. See: argos help", args[0])
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Usage = func() {}
	err := command(flags, args[1:])
	if errors.Is(err, flag.ErrHelp) {
		fmt.Println(commandHelp[args[0]])
	}
	return err
}

// options are shared by the commands that read a configuration.
type options struct {
	file, state string
	json        bool
}

func (o *options) register(flags *flag.FlagSet) {
	flags.StringVar(&o.file, "config", "", "")
	flags.StringVar(&o.state, "state", "", "")
	flags.BoolVar(&o.json, "json", false, "")
}

func (o *options) load() (*config.Config, error) {
	if o.file == "" {
		file, err := config.Find(".")
		if err != nil {
			return nil, err
		}
		o.file = file
	}
	return config.Load(o.file)
}

func (o *options) stateDir(c *config.Config) (string, error) {
	if o.state != "" {
		return o.state, nil
	}
	base, err := stateBase()
	if err != nil {
		return "", fmt.Errorf("%w. Choose a folder with --state", err)
	}
	if name := filepath.Base(c.Name); name != c.Name || name == "." || name == ".." {
		return "", errors.New("name cannot be a path. Choose a folder with --state")
	}
	return filepath.Join(base, c.Name), nil
}

func stateBase() (string, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "argos"), nil
}

// matches accepts a full name or a kind.
func matches(name, want string) bool { return name == want || strings.HasPrefix(name, want+"/") }

// sensors builds all checks or only the given ones, by full name or by kind.
func sensors(c *config.Config, only []string) ([]probe.Scheduled, error) {
	names := probe.Names(c)
	if len(names) == 0 {
		return nil, fmt.Errorf("nothing to watch in %s. Add [[disk]], [[http]], [[postgres]] or [[jobs]]", c.Path)
	}
	for _, want := range only {
		if !slices.ContainsFunc(names, func(name string) bool { return matches(name, want) }) {
			return nil, fmt.Errorf("no check named %q. There are: %s", want, strings.Join(names, ", "))
		}
	}
	return probe.Build(c, func(name string) bool {
		return len(only) == 0 || slices.ContainsFunc(only, func(want string) bool { return matches(name, want) })
	})
}

func runInit(flags *flag.FlagSet, args []string) error {
	user := flags.Bool("user", false, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	file := config.FileName
	if *user {
		dir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		file = filepath.Join(dir, "argos", config.FileName)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s already exists", file)
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(template)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	fmt.Printf("Created %s. Choose what to protect in it and run: argos check\n", file)
	return nil
}

func runValidate(flags *flag.FlagSet, args []string) error {
	var o options
	o.register(flags)
	if err := flags.Parse(args); err != nil {
		return err
	}
	c, err := o.load()
	if err != nil {
		return err
	}
	names := probe.Names(c)
	if len(names) > 0 {
		if _, err := sensors(c, nil); err != nil {
			return err
		}
		if _, err := notify.New(c.Notify, warn); err != nil {
			return err
		}
	}
	if c.Verify != nil {
		names = append(names, verify.Names(*c.Verify)...)
	}
	if c.Guard != nil {
		for _, r := range c.Guard.Create {
			names = append(names, "guard.create/"+r.Name)
		}
	}
	fmt.Printf("%s is valid: %s\n", c.Path, strings.Join(names, ", "))
	return nil
}

func warn(err error) { fmt.Fprintln(os.Stderr, "argos:", err) }

func runCheck(flags *flag.FlagSet, args []string) error {
	var o options
	o.register(flags)
	send := flags.Bool("notify", false, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	c, err := o.load()
	if err != nil {
		return err
	}
	list, err := sensors(c, flags.Args())
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var tracker *episode.Tracker
	if *send {
		var release func() error
		if tracker, release, err = o.track(c, 0); err != nil {
			return err
		}
		defer release()
	}

	results := make([]check.Result, len(list))
	var wg sync.WaitGroup
	for i, s := range list {
		wg.Go(func() { results[i] = s.Check(ctx) })
	}
	wg.Wait()
	if ctx.Err() != nil {
		return errors.New("interrupted")
	}
	worst := check.Worst(results)
	if o.json {
		if err := writeJSON(os.Stdout, map[string]any{"project": c.Name, "level": worst, "checks": results}, "  "); err != nil {
			return err
		}
	} else {
		printResults(os.Stdout, results)
	}
	var failed error
	if tracker != nil {
		for _, r := range results {
			failed = errors.Join(failed, tracker.Observe(ctx, time.Now(), r))
		}
	}
	if failed != nil {
		warn(failed)
	}
	if worst != check.OK {
		return Status(worst)
	}
	if failed != nil {
		return Status(check.Unknown)
	}
	return nil
}

// track prepares alerts and the state they need. release gives the state folder back.
func (o *options) track(c *config.Config, settle time.Duration) (*episode.Tracker, func() error, error) {
	notifier, err := notify.New(c.Notify, warn)
	if err != nil {
		return nil, nil, err
	}
	dir, err := o.stateDir(c)
	if err != nil {
		return nil, nil, err
	}
	store, err := episode.Open(dir)
	if err != nil {
		return nil, nil, err
	}
	tracker, err := episode.NewTracker(store, probe.Names(c))
	if err != nil {
		store.Close()
		return nil, nil, err
	}
	tracker.Project, tracker.Settle, tracker.Repeat, tracker.Send = c.Name, settle, c.Notify.Repeat.Duration, notifier.Send
	if !notifier.Channels() {
		warn(errors.New("no channel in [notify]: alerts only appear here"))
	}
	return tracker, store.Close, nil
}

// settle avoids an alert for each time a disk stops filling up for a moment.
const settle = 30 * time.Second

func runWatch(flags *flag.FlagSet, args []string) error {
	var o options
	o.register(flags)
	if err := flags.Parse(args); err != nil {
		return err
	}
	c, err := o.load()
	if err != nil {
		return err
	}
	list, err := sensors(c, flags.Args())
	if err != nil {
		return err
	}
	tracker, release, err := o.track(c, settle)
	if err != nil {
		return err
	}
	defer release()
	deliver := tracker.Send
	logged := map[string]time.Time{}
	tracker.Send = func(ctx context.Context, a episode.Alert) error {
		// A retried delivery is the same alert, so it is printed once.
		if key := a.Check + string(a.Event) + string(a.Level); logged[key] != a.Episode.Started {
			logged[key] = a.Episode.Started
			printAlert(os.Stdout, a, o.json)
		}
		return deliver(ctx, a)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	results := make(chan check.Result, 16)
	var wg sync.WaitGroup
	for _, s := range list {
		wg.Go(func() { repeat(ctx, s, results) })
	}
	go func() { wg.Wait(); close(results) }()
	if !o.json {
		fmt.Printf("Watching %s: %d checks from %s\n", c.Name, len(list), c.Path)
	}
	last := map[string]string{}
	for r := range results {
		text := ""
		if err := tracker.Observe(ctx, time.Now(), r); err != nil {
			text = err.Error()
		}
		if text != "" && text != last[r.Name] {
			warn(fmt.Errorf("%s: %s", r.Name, text))
		}
		last[r.Name] = text
	}
	return nil
}

// repeat runs a sensor on its interval. A check that takes longer than the interval delays
// the next one instead of overlapping it.
func repeat(ctx context.Context, s probe.Scheduled, results chan<- check.Result) {
	ticker := time.NewTicker(s.Every)
	defer ticker.Stop()
	for {
		r := s.Check(ctx)
		// A check cut short by the end of the program says nothing about its target.
		if ctx.Err() != nil {
			return
		}
		select {
		case results <- r:
		case <-ctx.Done():
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		}
	}
}

func runEpisodes(flags *flag.FlagSet, args []string) error {
	var o options
	o.register(flags)
	limit := flags.Int("limit", 20, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	c, err := o.load()
	if err != nil {
		return err
	}
	dir, err := o.stateDir(c)
	if err != nil {
		return err
	}
	past, err := episode.History(dir)
	if err != nil {
		return err
	}
	open, err := episode.Current(dir)
	if err != nil {
		return err
	}
	all := past
	for _, name := range slices.Sorted(maps.Keys(open)) {
		all = append(all, *open[name])
	}
	if *limit > 0 && len(all) > *limit {
		all = all[len(all)-*limit:]
	}
	if o.json {
		if all == nil {
			all = []episode.Episode{}
		}
		return writeJSON(os.Stdout, all, "  ")
	}
	if len(all) == 0 {
		fmt.Println("No episodes yet. They are recorded by: argos watch  or  argos check --notify")
		return nil
	}
	for _, e := range all {
		printEpisode(os.Stdout, e)
	}
	return nil
}

func writeJSON(w io.Writer, value any, indent string) error {
	out := json.NewEncoder(w)
	out.SetIndent("", indent)
	out.SetEscapeHTML(false)
	return out.Encode(value)
}
