package probe

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
)

// database returns the address of a disposable Postgres and a connection to it. Each test
// recreates the public schema.
func database(t *testing.T) (string, *pgx.Conn) {
	t.Helper()
	address := os.Getenv("ARGOS_TEST_DATABASE_URL")
	if address == "" {
		t.Skip("ARGOS_TEST_DATABASE_URL is not set")
	}
	conn := session(t, address)
	run(t, conn, "DROP SCHEMA public CASCADE; CREATE SCHEMA public; GRANT USAGE ON SCHEMA public TO public")
	return address, conn
}

func session(t *testing.T, address string) *pgx.Conn {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	return conn
}

func run(t *testing.T, conn *pgx.Conn, sql string) {
	t.Helper()
	if _, err := conn.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

func seconds(n float64) config.Duration {
	return config.Duration{Duration: time.Duration(n * float64(time.Second))}
}

func pg(address string) *postgres {
	return &postgres{config.Postgres{
		Name: "main", UsedWarn: 80, UsedCrit: 90,
		IdleInTransaction: seconds(60), LongQuery: seconds(60), LockWait: seconds(1),
	}, address}
}

func TestPostgresLocks(t *testing.T) {
	address, conn := database(t)
	run(t, conn, "CREATE TABLE t(id int); INSERT INTO t VALUES (1)")
	tx, err := conn.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), "UPDATE t SET id = 2"); err != nil {
		t.Fatal(err)
	}
	waiter := session(t, address)
	done := make(chan struct{})
	go func() { defer close(done); waiter.Exec(context.Background(), "UPDATE t SET id = 3") }()
	time.Sleep(200 * time.Millisecond)
	// Guardian treated any wait, however short, as critical.
	if r := pg(address).Check(t.Context()); r.Level != check.OK {
		t.Errorf("a short wait: %s %q", r.Level, r.Message)
	}
	time.Sleep(time.Second)
	if r := pg(address).Check(t.Context()); r.Level != check.Critical || !strings.Contains(r.Message, "waiting for a lock") {
		t.Errorf("a long wait: %s %q", r.Level, r.Message)
	}
	tx.Rollback(t.Context())
	<-done
}

func TestPostgresTransactionsAndLimits(t *testing.T) {
	address, conn := database(t)
	tx, err := conn.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	time.Sleep(100 * time.Millisecond)

	p := pg(address)
	p.IdleInTransaction = seconds(0.05)
	p.SizeLimit = 1
	r := p.Check(t.Context())
	if r.Level != check.Critical || !strings.Contains(r.Message, "left open") || !strings.Contains(r.Message, "of 1 B used") {
		t.Errorf("%s %q", r.Level, r.Message)
	}

	// With a limit of its own, Argos counts the database and not itself.
	p = pg(address)
	p.MaxConnections = 1
	if r := p.Check(t.Context()); r.Level != check.Critical || !strings.Contains(r.Message, "1 of 1 connections of this database") {
		t.Errorf("full: %s %q", r.Level, r.Message)
	}
	p.MaxConnections = 10
	if r := p.Check(t.Context()); r.Level != check.OK {
		t.Errorf("with room: %s %q", r.Level, r.Message)
	}
}

func TestPostgresSaysWhatItCannotSee(t *testing.T) {
	address, conn := database(t)
	run(t, conn, "DROP ROLE IF EXISTS argos_limited; CREATE ROLE argos_limited LOGIN PASSWORD 'limited'")
	t.Cleanup(func() { conn.Exec(context.Background(), "DROP ROLE argos_limited") })
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("argos_limited", "limited")
	r := pg(u.String()).Check(t.Context())
	if r.Metrics["connections"] < 1 || !strings.Contains(r.Message, "cannot be inspected") {
		t.Errorf("%s %q %v", r.Level, r.Message, r.Metrics)
	}
	u.User = url.UserPassword("argos_limited", "wr0ng")
	r = pg(u.String()).Check(t.Context())
	if r.Level != check.Critical || strings.Contains(r.Message, "wr0ng") {
		t.Errorf("wrong password: %s %q", r.Level, r.Message)
	}
}

// Heroku limits the user to 20 connections in a server that accepts hundreds.
func TestPostgresLimitOfTheRole(t *testing.T) {
	address, conn := database(t)
	run(t, conn, "DROP ROLE IF EXISTS argos_plan; CREATE ROLE argos_plan LOGIN PASSWORD 'plan' CONNECTION LIMIT 5")
	t.Cleanup(func() { conn.Exec(context.Background(), "DROP ROLE argos_plan") })
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("argos_plan", "plan")
	if r := pg(u.String()).Check(t.Context()); r.Level != check.OK {
		t.Errorf("empty: %s %q", r.Level, r.Message)
	}
	var busy []*pgx.Conn
	for range 4 {
		busy = append(busy, session(t, u.String()))
	}
	if r := pg(u.String()).Check(t.Context()); r.Level != check.Warning || !strings.Contains(r.Message, "4 of 5 connections of this user") {
		t.Errorf("almost full: %s %q", r.Level, r.Message)
	}
	busy = append(busy, session(t, u.String()))
	if r := pg(u.String()).Check(t.Context()); r.Level != check.Critical {
		t.Errorf("full: %s %q", r.Level, r.Message)
	}
	for _, c := range busy { // The role cannot be dropped while in use.
		c.Close(t.Context())
	}
}

func queue(address string) *jobs {
	return &jobs{config.Jobs{
		Name: "queue", Table: "public.runs", Kind: "kind", Status: "status", StartedAt: "started_at", FinishedAt: "finished_at",
		Running: []string{"running"}, Failed: []string{"failed"}, Succeeded: []string{"completed"},
		StuckWarn: seconds(600), StuckCrit: seconds(1200), FailuresWarn: 2, FailuresCrit: 3, Lookback: seconds(6 * 3600),
	}, address}
}

func TestJobs(t *testing.T) {
	address, conn := database(t)
	// An ENUM and a timestamp without zone, as many projects have.
	run(t, conn, `CREATE TYPE state AS ENUM ('running', 'failed', 'completed');
		CREATE TABLE runs(kind text, status state, started_at timestamp, finished_at timestamp)`)
	for name, tc := range map[string]struct {
		rows   string
		change func(*jobs)
		level  check.Level
		want   string
	}{
		"empty": {"", nil, check.OK, "0 running"},
		// Guardian called three healthy jobs at once a critical problem.
		"many healthy": {"('a','running',0,NULL),('b','running',1,NULL),('c','running',2,NULL),('c','running',2,NULL)", nil, check.OK, "4 running"},
		"stuck":        {"('a','running',11,NULL)", nil, check.Warning, "1 a running for up to 11m"},
		"very stuck":   {"('a','running',11,NULL),('a','running',90,NULL)", nil, check.Critical, "2 a running for up to 1h30m"},
		// Guardian lost the whole list and reported that nothing was running.
		"without a start time":           {"('a','running',NULL,NULL),('b','running',90,NULL)", nil, check.Critical, "1 a running without a start time"},
		"only without a start time":      {"('a','running',NULL,NULL)", nil, check.Unknown, "without a start time"},
		"failures in a row":              {"('a','completed',50,49),('a','failed',40,39),('a','failed',30,29),('a','failed',20,19)", nil, check.Critical, "a failed 3 times in a row"},
		"a success ended the failures":   {"('a','failed',50,49),('a','failed',40,39),('a','failed',30,29),('a','completed',20,19)", nil, check.OK, "0 running"},
		"another kind does not end them": {"('a','failed',50,49),('a','failed',40,39),('b','completed',20,19)", nil, check.Warning, "a failed 2 times"},
		"old failures":                   {"('a','failed',900,899),('a','failed',890,889),('a','failed',880,879)", nil, check.OK, "0 running"},
		"ignored":                        {"('a','failed',50,49),('a','failed',40,39),('a','running',90,NULL)", func(j *jobs) { j.Ignore = []string{"a"} }, check.OK, "0 running"},
		"without a kind":                 {"('a','failed',50,49),('b','failed',40,39)", func(j *jobs) { j.Kind = "" }, check.Warning, "jobs failed 2 times"},
		"kind with an escape sequence":   {"(E'x\\x1b[2J','running',90,NULL)", nil, check.Critical, "x [2J"},
		"missing column":                 {"", func(j *jobs) { j.Kind = "nope" }, check.Unknown, "nope"},
		"hostile column":                 {"", func(j *jobs) { j.Kind = `a"; DROP TABLE runs; --` }, check.Unknown, "does not exist"},
		"missing table":                  {"", func(j *jobs) { j.Table = "public.gone" }, check.Unknown, "gone"},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, conn, "TRUNCATE runs")
			if tc.rows != "" {
				run(t, conn, `INSERT INTO runs SELECT k, s::state, (now() AT TIME ZONE 'UTC') - b::float8 * interval '1 minute', (now() AT TIME ZONE 'UTC') - e::float8 * interval '1 minute'
					FROM (VALUES `+tc.rows+`) v(k, s, b, e)`)
			}
			j := queue(address)
			if tc.change != nil {
				tc.change(j)
			}
			if r := j.Check(t.Context()); r.Level != tc.level || !strings.Contains(r.Message, tc.want) {
				t.Errorf("%s %q, want %s %q", r.Level, r.Message, tc.level, tc.want)
			}
		})
	}
}
