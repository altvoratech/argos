package probe

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
)

type jobs struct {
	config.Jobs
	url string
}

func (j *jobs) Name() string { return "jobs/" + j.Jobs.Name }

type running struct {
	kind             string
	count, undated   int
	warned, critical int
	oldest           float64
}

type failing struct {
	kind  string
	count int
}

func (j *jobs) Check(ctx context.Context) check.Result {
	r := check.New(j.Name())
	conn, err := connect(ctx, j.url)
	if err != nil {
		r.Report(check.Unknown, "cannot connect: %v", err)
		return r
	}
	defer disconnect(conn)
	var active []running
	var failures []failing
	err = read(ctx, conn, func(ctx context.Context, tx pgx.Tx) error {
		if active, err = j.running(ctx, tx); err != nil {
			return err
		}
		failures, err = j.failing(ctx, tx)
		return err
	})
	if err != nil {
		r.Report(check.Unknown, "cannot measure: %v", err)
		return r
	}
	total := 0
	for _, a := range active {
		total += a.count
		oldest := check.Duration(time.Duration(a.oldest * float64(time.Second)))
		if a.critical > 0 {
			r.Report(check.Critical, "%d %s running for up to %s", a.warned, a.kind, oldest)
		} else if a.warned > 0 {
			r.Report(check.Warning, "%d %s running for up to %s", a.warned, a.kind, oldest)
		}
		if a.undated > 0 {
			r.Report(check.Unknown, "%d %s running without a start time", a.undated, a.kind)
		}
	}
	for _, f := range failures {
		level := check.Warning
		if f.count >= j.FailuresCrit {
			level = check.Critical
		}
		r.Report(level, "%s failed %d times in a row", f.kind, f.count)
	}
	r.Metrics["running"] = float64(total)
	if r.Message == "" {
		r.Message = fmt.Sprintf("%d running", total)
	}
	return r
}

func identifier(name string) string { return pgx.Identifier(strings.Split(name, ".")).Sanitize() }

// kind is the expression that groups jobs. Without a column, the whole table is one group.
func (j *jobs) kind() string {
	if j.Kind == "" {
		return "'jobs'::text"
	}
	return "COALESCE(" + identifier(j.Kind) + "::text, 'jobs')"
}

func (j *jobs) running(ctx context.Context, tx pgx.Tx) ([]running, error) {
	started := identifier(j.StartedAt)
	rows, err := tx.Query(ctx, fmt.Sprintf(`
		SELECT %[1]s,
			count(*)::int,
			(count(*) FILTER (WHERE %[2]s IS NULL))::int,
			(count(*) FILTER (WHERE %[2]s <= now() - $1::float8 * interval '1 second'))::int,
			(count(*) FILTER (WHERE %[2]s <= now() - $2::float8 * interval '1 second'))::int,
			COALESCE(EXTRACT(EPOCH FROM now() - min(%[2]s)), 0)::float8
		FROM %[3]s
		WHERE %[4]s::text = ANY($3::text[]) AND NOT %[1]s = ANY($4::text[])
		GROUP BY 1 ORDER BY 1`,
		j.kind(), started, identifier(j.Table), identifier(j.Status)),
		j.StuckWarn.Seconds(), j.StuckCrit.Seconds(), j.Running, list(j.Ignore))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (running, error) {
		var a running
		return a, row.Scan(&a.kind, &a.count, &a.undated, &a.warned, &a.critical, &a.oldest)
	})
}

// failing counts the failures of each kind since its last success. Old failures that a
// success followed say nothing about now.
func (j *jobs) failing(ctx context.Context, tx pgx.Tx) ([]failing, error) {
	at := identifier(j.StartedAt)
	if j.FinishedAt != "" {
		at = "COALESCE(" + identifier(j.FinishedAt) + ", " + at + ")"
	}
	rows, err := tx.Query(ctx, fmt.Sprintf(`
		WITH recent AS (
			SELECT %[1]s AS kind, %[2]s AS at, %[3]s::text = ANY($2::text[]) AS failed
			FROM %[4]s
			WHERE %[2]s > now() - $1::float8 * interval '1 second'
				AND (%[3]s::text = ANY($2::text[]) OR %[3]s::text = ANY($3::text[]))
				AND NOT %[1]s = ANY($4::text[])
		), success AS (
			SELECT kind, max(at) AS at FROM recent WHERE NOT failed GROUP BY kind
		)
		SELECT r.kind, count(*)::int
		FROM recent r LEFT JOIN success s USING (kind)
		WHERE r.failed AND (s.at IS NULL OR r.at > s.at)
		GROUP BY 1 HAVING count(*) >= $5 ORDER BY 1`,
		j.kind(), at, identifier(j.Status), identifier(j.Table)),
		j.Lookback.Seconds(), j.Failed, j.Succeeded, list(j.Ignore), j.FailuresWarn)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (failing, error) {
		var f failing
		return f, row.Scan(&f.kind, &f.count)
	})
}

// list avoids NULL, which would make every comparison with ANY unknown.
func list(items []string) []string {
	if items == nil {
		return []string{}
	}
	return items
}
