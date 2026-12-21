// Package sqldb opens the Postgres pool and holds the helpers that every store
// uses, including tenant transactions.
package sqldb

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Errors that stores map to business errors.
var (
	ErrNotFound  = errors.New("sqldb: not found")
	ErrDuplicate = errors.New("sqldb: duplicate entry")
)

// Querier is satisfied by *pgxpool.Pool and pgx.Tx.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Pool is the connection pool. The app layer names it, and Tx, through these
// aliases, so a lint rule can keep the pgx packages out of app/domain.
type Pool = pgxpool.Pool

// Tx is a transaction. See Pool.
type Tx = pgx.Tx

// ConnectTimeout bounds one connection attempt when the URL sets none.
const ConnectTimeout = 5 * time.Second

// Config holds pool settings.
type Config struct {
	URL      string
	MaxConns int32
}

// Open creates a pool and checks that the database answers.
func Open(ctx context.Context, cfg Config) (*pgxpool.Pool, error) {
	pc, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, errors.New("sqldb: parse DATABASE_URL failed") // never echo the URL, it holds the password
	}
	if cfg.MaxConns > 0 {
		pc.MaxConns = cfg.MaxConns
	}
	pc.MaxConnIdleTime = 5 * time.Minute
	pc.ConnConfig.Tracer = Tracer{}
	// A URL can set connect_timeout. Without it a dial to a dead host waits
	// for the OS TCP timeout, minutes on Linux.
	if pc.ConnConfig.ConnectTimeout == 0 {
		pc.ConnConfig.ConnectTimeout = ConnectTimeout
	}
	// now() and timestamptz text follow the session zone, so pin it.
	pc.ConnConfig.RuntimeParams["timezone"] = "UTC"

	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, fmt.Errorf("sqldb: open: %w", err)
	}
	return pool, nil
}

// StatusCheck pings the database within timeout.
func StatusCheck(ctx context.Context, pool *pgxpool.Pool, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return pool.Ping(ctx)
}

// Role is the database role that a pool connects as.
type Role struct {
	Name      string
	Superuser bool
	BypassRLS bool
}

// CurrentRole returns the role of the pool's connections. A superuser or a
// BYPASSRLS role ignores every Row-Level Security policy.
func CurrentRole(ctx context.Context, pool *pgxpool.Pool) (Role, error) {
	var r Role
	err := pool.QueryRow(ctx, "SELECT rolname, rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user").
		Scan(&r.Name, &r.Superuser, &r.BypassRLS)
	if err != nil {
		return Role{}, fmt.Errorf("sqldb: current role: %w", err)
	}
	return r, nil
}

// Duplicate wraps err in sentinel when err is a unique violation, so callers
// branch on their own domain's error. Other errors pass through.
func Duplicate(err, sentinel error) error {
	if errors.Is(MapError(err), ErrDuplicate) {
		return fmt.Errorf("%w: %w", sentinel, err)
	}
	return err
}

// MapError turns driver errors into the package errors.
func MapError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" {
		return ErrDuplicate
	}
	return err
}

// InTenantTx runs fn in a transaction where the Row-Level Security policies
// see tenantID.
func InTenantTx(ctx context.Context, pool *pgxpool.Pool, tenantID uuid.UUID, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := SetTenant(ctx, tx, tenantID); err != nil {
			return err
		}
		return fn(tx)
	})
}

// ErrOtherTenant means the transaction already serves another tenant.
var ErrOtherTenant = errors.New("sqldb: the transaction already serves another tenant")

// SetTenant sets app.tenant_id for the current transaction only. A
// transaction serves one tenant, so a second, different tenant fails.
func SetTenant(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID) error {
	// is_local=true instead of SET: a session setting would stay on the pooled
	// connection and leak the tenant to its next user.
	const q = `SELECT set_config('app.tenant_id', $1, true)
		WHERE coalesce(current_setting('app.tenant_id', true), '') IN ('', $1)`
	tag, err := tx.Exec(ctx, q, tenantID.String())
	if err != nil {
		return fmt.Errorf("sqldb: set tenant: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrOtherTenant
	}
	return nil
}

// SetUser lets the current transaction read userID's own memberships in
// every tenant. Sign-in and bearer auth need them before a tenant is known.
func SetUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	if _, err := tx.Exec(ctx, "SELECT set_config('app.user_id', $1, true)", userID.String()); err != nil {
		return fmt.Errorf("sqldb: set user: %w", err)
	}
	return nil
}

// InPlatformTx runs fn in a transaction that sees the job queue and the
// expired rows of every tenant. Only the job queue and the expiry sweeps may
// call it. A forbidigo rule keeps it out of every other package.
func InPlatformTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT set_config('app.platform', 'on', true)"); err != nil {
			return fmt.Errorf("sqldb: set platform: %w", err)
		}
		return fn(tx)
	})
}
