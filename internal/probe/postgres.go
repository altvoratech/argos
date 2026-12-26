package probe

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
)

const (
	connectTimeout = 8 * time.Second
	queryTimeout   = 10 * time.Second
	// A burst of connections that ends within the samples is not a full pool.
	connectionSamples = 3
	sampleInterval    = time.Second
)

// connect tries more than once: a dropped packet is not an outage.
func connect(ctx context.Context, url string) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, errors.New("invalid database address")
	}
	// Poolers in transaction mode do not keep prepared statements.
	cfg.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	cfg.RuntimeParams["application_name"] = "argos"
	for attempt := 1; ; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, connectTimeout)
		conn, err := pgx.ConnectConfig(attemptCtx, cfg)
		cancel()
		if err == nil {
			return conn, nil
		}
		if attempt == 3 || wait(ctx, retryDelay) != nil {
			return nil, reason(err)
		}
	}
}

func disconnect(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = conn.Close(ctx)
}

// read runs fn in a read-only transaction. The settings are local to it, so they work
// through poolers and leave nothing behind in a shared connection.
func read(ctx context.Context, conn *pgx.Conn, fn func(context.Context, pgx.Tx) error) error {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return reason(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // Nothing was written.
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout = '8s'; SET LOCAL timezone = 'UTC'"); err != nil {
		return reason(err)
	}
	if err := fn(ctx, tx); err != nil {
		return reason(err)
	}
	return nil
}

// reason keeps the server's message and drops addresses and user names from the rest.
func reason(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return fmt.Errorf("%s (%s)", pg.Message, pg.Code)
	}
	return cause(err)
}

type postgres struct {
	config.Postgres
	url string
}

func (p *postgres) Name() string { return "postgres/" + p.Postgres.Name }

// scopes hold one number for each thing that Postgres can limit. Plans of shared servers,
// such as Heroku's, limit the user, far below what the server accepts.
type scopes struct{ server, role, database int }

type activity struct {
	used               scopes
	idle, long, hidden int
}

// tightest returns the limit that is closest to running out. A limit of zero does not exist.
func (used scopes) tightest(limit scopes) (int, int, string) {
	n, of, name := used.server, limit.server, ""
	for _, s := range []struct {
		used, limit int
		name        string
	}{{used.role, limit.role, " of this user"}, {used.database, limit.database, " of this database"}} {
		if s.limit > 0 && (of == 0 || percentage(s.used, s.limit) >= percentage(n, of)) {
			n, of, name = s.used, s.limit, s.name
		}
	}
	return n, of, name
}

func (p *postgres) Check(ctx context.Context) check.Result {
	r := check.New(p.Name())
	conn, err := connect(ctx, p.url)
	if err != nil {
		r.Report(check.Critical, "cannot connect: %v", err)
		return r
	}
	defer disconnect(conn)

	limit, waiting := scopes{database: p.MaxConnections}, 0
	var size int64
	err = read(ctx, conn, func(ctx context.Context, tx pgx.Tx) error {
		if p.MaxConnections == 0 {
			// Superusers ignore the limits of their role and of the database.
			if err := tx.QueryRow(ctx, `
				SELECT current_setting('max_connections')::int - current_setting('superuser_reserved_connections')::int,
					CASE WHEN r.rolsuper THEN 0 ELSE greatest(r.rolconnlimit, 0) END,
					CASE WHEN r.rolsuper THEN 0 ELSE greatest(d.datconnlimit, 0) END
				FROM pg_roles r, pg_database d
				WHERE r.rolname = session_user AND d.datname = current_database()`,
			).Scan(&limit.server, &limit.role, &limit.database); err != nil {
				return err
			}
		}
		if p.SizeLimit > 0 {
			if err := tx.QueryRow(ctx, `SELECT pg_database_size(current_database())`).Scan(&size); err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx, `
			SELECT count(DISTINCT l.pid)
			FROM pg_locks l JOIN pg_stat_activity a USING (pid)
			WHERE a.datname = current_database() AND NOT l.granted
				AND l.waitstart < now() - $1::float8 * interval '1 second'`,
			p.LockWait.Seconds()).Scan(&waiting)
	})
	var now activity
	var used, of int
	var scope string
	for i := 0; err == nil && i < connectionSamples; i++ {
		var sample activity
		// Each sample needs its own transaction, which otherwise sees a fixed snapshot.
		if sample, err = p.activity(ctx, conn); err != nil {
			break
		}
		n, limited, name := sample.used.tightest(limit)
		if i == 0 || percentage(n, limited) < percentage(used, of) {
			now, used, of, scope = sample, n, limited, name
		}
		if percentage(n, limited) < p.UsedWarn {
			break
		}
		if i < connectionSamples-1 {
			err = wait(ctx, sampleInterval)
		}
	}
	if err != nil {
		r.Report(check.Unknown, "cannot measure: %v", err)
		return r
	}

	busy := percentage(used, of)
	r.Metrics["connections"] = float64(used)
	r.Metrics["connections_limit"] = float64(of)
	summary := fmt.Sprintf("%d of %d connections%s in use", used, of, scope)
	switch {
	case busy >= p.UsedCrit:
		r.Report(check.Critical, "%s", summary)
	case busy >= p.UsedWarn:
		r.Report(check.Warning, "%s", summary)
	}
	if waiting > 0 {
		r.Report(check.Critical, "%d sessions waiting for a lock for more than %s", waiting, check.Duration(p.LockWait.Duration))
	}
	if now.idle > 0 {
		r.Report(check.Warning, "%d transactions left open for more than %s", now.idle, check.Duration(p.IdleInTransaction.Duration))
	}
	if now.long > 0 {
		r.Report(check.Warning, "%d queries running for more than %s", now.long, check.Duration(p.LongQuery.Duration))
	}
	if p.SizeLimit > 0 {
		r.Metrics["size_bytes"] = float64(size)
		full := float64(size) / float64(p.SizeLimit) * 100
		level := check.OK
		if full >= p.UsedCrit {
			level = check.Critical
		} else if full >= p.UsedWarn {
			level = check.Warning
		}
		if level != check.OK {
			r.Report(level, "%s of %s used", check.Bytes(uint64(size)), check.Bytes(uint64(p.SizeLimit)))
		}
	}
	if r.Message == "" {
		r.Message = summary
	}
	if now.hidden > 0 {
		r.Message += fmt.Sprintf(" (%d sessions of other users cannot be inspected; grant pg_read_all_stats)", now.hidden)
	}
	return r
}

func percentage(part, total int) float64 {
	if total <= 0 {
		return 100
	}
	return float64(part) / float64(total) * 100
}

// activity counts sessions. Postgres hides the state and the type of sessions of other
// users, which stay in the totals.
func (p *postgres) activity(ctx context.Context, conn *pgx.Conn) (activity, error) {
	var a activity
	err := read(ctx, conn, func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			SELECT
				count(*),
				count(*) FILTER (WHERE usename = session_user),
				count(*) FILTER (WHERE datname = current_database()),
				count(*) FILTER (WHERE datname = current_database() AND state LIKE 'idle in transaction%'
					AND state_change < now() - $1::float8 * interval '1 second'),
				count(*) FILTER (WHERE datname = current_database() AND state = 'active'
					AND query_start < now() - $2::float8 * interval '1 second'),
				count(*) FILTER (WHERE datname = current_database() AND backend_type IS NULL)
			FROM pg_stat_activity
			WHERE datname IS NOT NULL AND (backend_type = 'client backend' OR backend_type IS NULL)
				AND pid <> pg_backend_pid() AND application_name IS DISTINCT FROM 'argos'`,
			p.IdleInTransaction.Seconds(), p.LongQuery.Seconds(),
		).Scan(&a.used.server, &a.used.role, &a.used.database, &a.idle, &a.long, &a.hidden)
	})
	return a, err
}
