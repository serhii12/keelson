package jobs_test

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/serhii12/keelson/business/sdk/dbtest"
	"github.com/serhii12/keelson/business/sdk/jobs"
	"github.com/serhii12/keelson/business/sdk/sqldb"
)

func TestFailedJobsRetryWithJitterOrDieAtOnce(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()
	q := jobs.New(db.Pool, slog.New(slog.DiscardHandler), true)
	q.Handle("flaky", func(context.Context, jobs.Job) error { return errors.New("upstream down") })
	q.Handle("broken", func(context.Context, jobs.Job) error { return jobs.Permanent(errors.New("payload does not decode")) })

	for range 8 {
		if err := enqueue(ctx, db, uuid.Nil(), "flaky", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := enqueue(ctx, db, uuid.Nil(), "broken", time.Now()); err != nil {
		t.Fatal(err)
	}
	for {
		found, err := q.RunOne(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !found {
			break
		}
	}

	var status string
	var attempts int
	// tenant:exempt platform jobs in a test database.
	if err := db.Admin(t).QueryRow(ctx, `SELECT status, attempts FROM jobs WHERE kind = 'broken'`).Scan(&status, &attempts); err != nil {
		t.Fatal(err)
	}
	if status != "dead" || attempts != 1 {
		t.Fatalf("a permanent failure: status %s after %d attempts, want dead after 1", status, attempts)
	}

	// The first retry waits 1 to 2 s. Eight jobs that failed together must not
	// all come back at the same instant.
	var distinct int
	var minWait, maxWait float64
	// tenant:exempt platform jobs in a test database.
	err := db.Admin(t).QueryRow(ctx, `SELECT count(DISTINCT run_at - updated_at), min(extract(epoch FROM run_at - updated_at)), max(extract(epoch FROM run_at - updated_at))
		FROM jobs WHERE kind = 'flaky' AND status = 'queued'`).Scan(&distinct, &minWait, &maxWait)
	if err != nil {
		t.Fatal(err)
	}
	if distinct < 4 || minWait < 1 || maxWait > 2.01 {
		t.Fatalf("retries: %d distinct waits from %.3f to %.3f s; want them spread over 1 to 2 s", distinct, minWait, maxWait)
	}
}

func TestOldestDueCountsOnlyJobsThatWaitForAWorker(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()
	q := jobs.New(db.Pool, slog.New(slog.DiscardHandler), true)

	// A retry in backoff is not late, and neither is a finished or dead job.
	if err := enqueue(ctx, db, uuid.Nil(), "backoff", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"done", "dead"} {
		if err := enqueue(ctx, db, uuid.Nil(), status, time.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		// tenant:exempt platform jobs in a test database.
		if _, err := db.Admin(t).Exec(ctx, `UPDATE jobs SET status = $1 WHERE kind = $1`, status); err != nil {
			t.Fatal(err)
		}
	}
	if age, err := q.OldestDue(ctx); err != nil || age != 0 {
		t.Fatalf("no job waits for a worker: got %v, %v, want 0", age, err)
	}

	if err := enqueue(ctx, db, uuid.Nil(), "late", time.Now().Add(-10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	age, err := q.OldestDue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if age < 9*time.Minute || age > 11*time.Minute {
		t.Fatalf("a job due 10 minutes ago: got %v", age)
	}
}

func TestOneTenantsBacklogDoesNotDelayAnotherTenant(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()
	q := jobs.New(db.Pool, slog.New(slog.DiscardHandler), true)
	var order []uuid.UUID
	q.Handle("work", func(_ context.Context, j jobs.Job) error {
		order = append(order, j.TenantID)
		return nil
	})

	flood, quiet := tenant(t, db), tenant(t, db)
	start := time.Now().Add(-time.Minute)
	for i := range 40 {
		if err := enqueue(ctx, db, flood, "work", start.Add(time.Duration(i)*time.Millisecond)); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		if _, err := q.RunOne(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// The quiet tenant's jobs are the newest due jobs in the queue.
	for range 2 {
		if err := enqueue(ctx, db, quiet, "work", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	for {
		found, err := q.RunOne(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !found {
			break
		}
	}

	// The bound: a due job waits for at most one job of each other tenant.
	var at []int
	for i, id := range order {
		if id == quiet {
			at = append(at, i+1)
		}
	}
	if !slices.Equal(at, []int{4, 6}) || len(order) != 42 {
		t.Fatalf("the quiet tenant's jobs ran as jobs %v of %d; want 4 and 6, taking turns with the flood", at, len(order))
	}
}

// enqueue adds a job in the tenant's scope, or in the platform scope for a
// platform job, as the app and the scheduler do.
func enqueue(ctx context.Context, db *dbtest.Database, tenantID uuid.UUID, kind string, runAt time.Time) error {
	add := func(tx pgx.Tx) error { return jobs.Enqueue(ctx, tx, tenantID, kind, struct{}{}, runAt) }
	if tenantID == uuid.Nil() {
		return sqldb.InPlatformTx(ctx, db.Pool, add)
	}
	return sqldb.InTenantTx(ctx, db.Pool, tenantID, add)
}

func tenant(t *testing.T, db *dbtest.Database) uuid.UUID {
	t.Helper()
	id := uuid.NewV7()
	if _, err := db.Pool.Exec(t.Context(), `INSERT INTO tenants (id, name) VALUES ($1, 'acme')`, id); err != nil {
		t.Fatal(err)
	}
	return id
}
