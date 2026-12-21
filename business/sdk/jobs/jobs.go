// Package jobs is a background job queue in the app's Postgres database. It
// is Postgres-only because FOR UPDATE SKIP LOCKED is not portable.
package jobs

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/serhii12/keelson/business/sdk/sqldb"
	fotel "github.com/serhii12/keelson/foundation/otel"
)

// Job is a claimed job.
type Job struct {
	ID          uuid.UUID
	TenantID    uuid.UUID // uuid.Nil() for platform jobs
	Kind        string
	Payload     []byte
	Attempt     int
	MaxAttempts int
	RunAt       time.Time
	ClaimedAt   time.Time
}

// LastAttempt reports whether a failure now makes the job dead.
func (j Job) LastAttempt() bool { return j.Attempt >= j.MaxAttempts }

// Handler runs one job kind. Return an error to retry, or wrap it with
// Permanent when a retry cannot help.
type Handler func(ctx context.Context, j Job) error

// ErrPermanent marks a failure that no retry can fix, such as a payload that
// does not decode. The job goes dead at once.
var ErrPermanent = errors.New("permanent job failure")

// Permanent wraps err so the queue does not retry it.
func Permanent(err error) error { return fmt.Errorf("%w: %w", ErrPermanent, err) }

// Enqueue adds a job in q. Pass the caller's transaction so the job exists
// only if the business write commits.
func Enqueue[P any](ctx context.Context, q sqldb.Querier, tenantID uuid.UUID, kind string, payload P, runAt time.Time) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("jobs: payload: %w", err)
	}
	var tenant *uuid.UUID
	if tenantID != uuid.Nil() {
		tenant = &tenantID
	}
	const sql = `INSERT INTO jobs (id, tenant_id, kind, payload, run_at) VALUES ($1, $2, $3, $4, $5)`
	if _, err := q.Exec(ctx, sql, uuid.NewV7(), tenant, kind, data, runAt); err != nil {
		return fmt.Errorf("jobs: enqueue: %w", err)
	}
	return nil
}

// EnqueueSlot adds a cron slot. Many schedulers can call it for the same slot
// and exactly one row exists afterwards.
func EnqueueSlot(ctx context.Context, pool *pgxpool.Pool, kind string, slot time.Time) error {
	// tenant:exempt platform cron slots belong to no tenant.
	const sql = `INSERT INTO jobs (id, kind, run_at, scheduled_for) VALUES ($1, $2, $3, $3)
		ON CONFLICT (kind, scheduled_for) DO NOTHING`
	err := sqldb.InPlatformTx(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, sql, uuid.NewV7(), kind, slot)
		return err
	})
	if err != nil {
		return fmt.Errorf("jobs: enqueue slot: %w", err)
	}
	return nil
}

// Queue claims and runs jobs.
type Queue struct {
	pool      *pgxpool.Pool
	log       *slog.Logger
	exporting bool
	handlers  map[string]Handler
	poll      time.Duration
	stuck     time.Duration
}

// New returns a Queue. Without an exporter, each job writes its wide event
// as one canonical log line.
func New(pool *pgxpool.Pool, log *slog.Logger, exporting bool) *Queue {
	return &Queue{pool: pool, log: log, exporting: exporting, handlers: map[string]Handler{}, poll: time.Second, stuck: 5 * time.Minute}
}

// Handle registers h for kind.
func (q *Queue) Handle(kind string, h Handler) { q.handlers[kind] = h }

// Claim takes the next due job, or returns false. Tenants with due jobs take
// turns: the one whose last job started longest ago goes first, and its
// oldest due job runs. So a due job waits for at most one job of each other
// tenant, however many jobs they queued. Platform jobs, which have no
// tenant, take turns as one more tenant.
func (q *Queue) Claim(ctx context.Context) (Job, bool, error) {
	// tenant:exempt the worker serves every tenant; each handler opens its own tenant transaction.
	const candidates = `SELECT d.tenant_id FROM (
			SELECT tenant_id, min(run_at) AS oldest FROM jobs
			WHERE status = 'queued' AND run_at <= now() GROUP BY tenant_id
		) d
		ORDER BY CASE WHEN d.tenant_id IS NULL
			THEN (SELECT max(s.started_at) FROM jobs s WHERE s.tenant_id IS NULL)
			ELSE (SELECT max(s.started_at) FROM jobs s WHERE s.tenant_id = d.tenant_id)
		END NULLS FIRST, d.oldest
		LIMIT 8`
	const claim = `UPDATE jobs
		SET status = 'running', locked_at = now(), started_at = now(), attempts = attempts + 1, updated_at = now()
		WHERE id = (
			SELECT id FROM jobs
			WHERE status = 'queued' AND run_at <= now() AND %s
			ORDER BY run_at
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id, tenant_id, kind, payload, attempts, max_attempts, run_at, locked_at`

	var j Job
	var found bool
	err := sqldb.InPlatformTx(ctx, q.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, candidates)
		if err != nil {
			return err
		}
		tenants, err := pgx.CollectRows(rows, pgx.RowTo[*uuid.UUID])
		if err != nil {
			return err
		}
		// Another worker can hold every due job of the first tenant, so try the next.
		for _, tenant := range tenants {
			sql, args := fmt.Sprintf(claim, "tenant_id IS NULL"), []any{}
			if tenant != nil {
				sql, args = fmt.Sprintf(claim, "tenant_id = $1"), []any{*tenant}
			}
			var got *uuid.UUID
			err := tx.QueryRow(ctx, sql, args...).Scan(&j.ID, &got, &j.Kind, &j.Payload, &j.Attempt, &j.MaxAttempts, &j.RunAt, &j.ClaimedAt)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if got != nil {
				j.TenantID = *got
			}
			found = true
			return nil
		}
		return nil
	})
	if err != nil {
		return Job{}, false, fmt.Errorf("jobs: claim: %w", err)
	}
	return j, found, nil
}

// RunOne claims and runs one job. It reports whether it found one.
func (q *Queue) RunOne(ctx context.Context) (bool, error) {
	j, ok, err := q.Claim(ctx)
	if err != nil || !ok {
		return false, err
	}

	start := time.Now()
	attrs := []attribute.KeyValue{
		attribute.String("app.job.kind", j.Kind),
		attribute.Int("app.job.attempt", j.Attempt),
		attribute.Int64("app.job.queue_delay_ms", j.ClaimedAt.Sub(j.RunAt).Milliseconds()),
		attribute.String("app.tenant_id", j.TenantID.String()),
	}
	ctx, span := otel.Tracer("jobs").Start(ctx, "job "+j.Kind,
		trace.WithNewRoot(),
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(attrs...))
	defer span.End()

	var stats sqldb.Stats
	var event fotel.Event
	ctx = fotel.WithEvent(sqldb.WithStats(ctx, &stats), &event)

	h, found := q.handlers[j.Kind]
	runErr := errNoHandler
	if found {
		runErr = safeRun(ctx, h, j)
	}

	status, finishErr := q.finish(ctx, j, runErr)

	attrs = append(attrs,
		attribute.String("app.job.status", status),
		attribute.Int64("duration_ms", time.Since(start).Milliseconds()),
		attribute.Int64("app.db.query_count", stats.Count.Load()),
		attribute.Int64("app.db.duration_ms", time.Duration(stats.DurationNs.Load()).Milliseconds()),
	)
	level := slog.LevelInfo
	if runErr != nil {
		attrs = append(attrs, attribute.String("app.error.kind", errorKind(runErr)))
		span.SetStatus(codes.Error, "job failed")
		level = slog.LevelError
		q.log.ErrorContext(ctx, "job failed", "kind", j.Kind, "attempt", j.Attempt, "err", runErr)
	}
	attrs = append(attrs, event.Attrs()...)
	span.SetAttributes(attrs...)
	if !q.exporting {
		fotel.LogCanonical(ctx, q.log, level, attrs)
	}

	return true, finishErr
}

var (
	errNoHandler = errors.New("no handler for kind")
	errPanic     = errors.New("panic")
)

func errorKind(err error) string {
	switch {
	case errors.Is(err, ErrPermanent):
		return "permanent"
	case errors.Is(err, errNoHandler):
		return "no_handler"
	case errors.Is(err, errPanic):
		return "panic"
	}
	return "job_failed"
}

func (q *Queue) finish(ctx context.Context, j Job, runErr error) (string, error) {
	if runErr == nil {
		// tenant:exempt finishing a claimed job by id.
		return "done", q.platformExec(ctx, `UPDATE jobs SET status = 'done', locked_at = NULL, updated_at = now() WHERE id = $1`, j.ID)
	}

	permanent := errors.Is(runErr, ErrPermanent)
	status := "retry"
	if permanent || j.LastAttempt() {
		status = "dead"
	}
	// tenant:exempt finishing a claimed job by id.
	const sql = `UPDATE jobs SET
		status = CASE WHEN $4 OR attempts >= max_attempts THEN 'dead' ELSE 'queued' END,
		run_at = now() + $2::interval, locked_at = NULL, last_error = $3, updated_at = now()
		WHERE id = $1`
	return status, q.platformExec(ctx, sql, j.ID, backoff(j.Attempt).String(), truncate(runErr.Error(), 1000), permanent)
}

func (q *Queue) platformExec(ctx context.Context, sql string, args ...any) error {
	return sqldb.InPlatformTx(ctx, q.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	})
}

// backoff doubles per attempt up to an hour, with equal jitter: jobs that
// failed together, for example on one outage, do not all retry together.
func backoff(attempt int) time.Duration {
	base := time.Duration(math.Min(math.Pow(2, float64(attempt)), 3600)) * time.Second
	return base/2 + rand.N(base/2+1) //nolint:gosec // retry jitter needs no secrecy
}

func safeRun(ctx context.Context, h Handler, j Job) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%w: %v", errPanic, r)
		}
	}()
	return h(ctx, j)
}

// Reap requeues jobs stuck in running, for example after a crash mid-job.
func (q *Queue) Reap(ctx context.Context) (int64, error) {
	// tenant:exempt platform housekeeping across every tenant.
	const sql = `UPDATE jobs SET status = 'queued', locked_at = NULL, updated_at = now()
		WHERE status = 'running' AND locked_at < now() - $1::interval`
	var n int64
	err := sqldb.InPlatformTx(ctx, q.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, sql, q.stuck.String())
		n = tag.RowsAffected()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("jobs: reap: %w", err)
	}
	return n, nil
}

// Run works until ctx ends. It drains the due jobs, then sleeps for poll.
func (q *Queue) Run(ctx context.Context) {
	reap := time.NewTicker(time.Minute)
	defer reap.Stop()
	poll := time.NewTimer(0)
	defer poll.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-reap.C:
			if _, err := q.Reap(ctx); err != nil {
				q.log.ErrorContext(ctx, "job reaper", "err", err)
			}
		case <-poll.C:
			for ctx.Err() == nil {
				found, err := q.RunOne(ctx)
				if err != nil {
					q.log.ErrorContext(ctx, "job worker", "err", err)
					break
				}
				if !found {
					break
				}
			}
			poll.Reset(q.poll)
		}
	}
}

// OldestDue returns how long the oldest due job has waited to be claimed,
// or 0 when none waits. A job that waits for its retry backoff is not due.
func (q *Queue) OldestDue(ctx context.Context) (time.Duration, error) {
	// tenant:exempt platform housekeeping across every tenant.
	const sql = `SELECT coalesce(extract(epoch FROM now() - min(run_at)), 0)::float8
		FROM jobs WHERE status = 'queued' AND run_at <= now()`
	var secs float64
	err := sqldb.InPlatformTx(ctx, q.pool, func(tx pgx.Tx) error { return tx.QueryRow(ctx, sql).Scan(&secs) })
	if err != nil {
		return 0, fmt.Errorf("jobs: oldest due: %w", err)
	}
	return time.Duration(secs * float64(time.Second)), nil
}

// Watch logs the age of the oldest due job once a minute until ctx ends.
// It runs apart from Run, so a long backlog or a stuck handler cannot
// silence it. The oldest-job alert in zarf/otel/alerts.md reads this line.
func (q *Queue) Watch(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			age, err := q.OldestDue(ctx)
			if err != nil {
				if ctx.Err() == nil {
					q.log.ErrorContext(ctx, "job queue", "err", err)
				}
				continue
			}
			q.log.InfoContext(ctx, "job queue", "oldest_due_s", int64(age.Seconds()))
		}
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
