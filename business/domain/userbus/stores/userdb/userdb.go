// Package userdb is the Postgres adapter for userbus.Storer.
package userdb

import (
	"context"
	"errors"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/domain/auditbus/stores/auditdb"
	"github.com/serhii12/keelson/business/domain/userbus"
	"github.com/serhii12/keelson/business/sdk/sqldb"
)

// Store implements userbus.Storer.
type Store struct {
	pool *pgxpool.Pool
	q    sqldb.Querier
}

// New returns a Store on the pool.
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool, q: pool} }

// WithinTx runs fn with a Store bound to one transaction.
func (s *Store) WithinTx(ctx context.Context, fn func(userbus.Storer) error) error {
	if _, inTx := s.q.(pgx.Tx); inTx {
		return fn(s)
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return fn(&Store{pool: s.pool, q: tx})
	})
}

// QueryByIdentity implements userbus.Storer.
func (s *Store) QueryByIdentity(ctx context.Context, issuer, subject string) (userbus.User, error) {
	// tenant:exempt users are global; sign-in looks them up before a tenant is known.
	const q = `SELECT id, issuer, subject, email, name, disabled, created_at FROM users WHERE issuer = $1 AND subject = $2`
	return s.one(ctx, q, issuer, subject)
}

// QueryByID implements userbus.Storer.
func (s *Store) QueryByID(ctx context.Context, id uuid.UUID) (userbus.User, error) {
	// tenant:exempt users are global; callers check membership separately.
	const q = `SELECT id, issuer, subject, email, name, disabled, created_at FROM users WHERE id = $1`
	return s.one(ctx, q, id)
}

func (s *Store) one(ctx context.Context, q string, args ...any) (userbus.User, error) {
	var u userbus.User
	err := s.q.QueryRow(ctx, q, args...).Scan(&u.ID, &u.Issuer, &u.Subject, &u.Email, &u.Name, &u.Disabled, &u.CreatedAt)
	if err != nil {
		if errors.Is(sqldb.MapError(err), sqldb.ErrNotFound) {
			return userbus.User{}, userbus.ErrNotFound
		}
		return userbus.User{}, fmt.Errorf("userdb: query: %w", err)
	}
	return u, nil
}

// Create implements userbus.Storer.
func (s *Store) Create(ctx context.Context, u userbus.User) error {
	// tenant:exempt users are global.
	const q = `INSERT INTO users (id, issuer, subject, email, name, disabled, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7)`
	if _, err := s.q.Exec(ctx, q, u.ID, u.Issuer, u.Subject, u.Email, u.Name, u.Disabled, u.CreatedAt); err != nil {
		return fmt.Errorf("userdb: create: %w", sqldb.Duplicate(err, userbus.ErrExists))
	}
	return nil
}

// CreateTenant implements userbus.Storer.
func (s *Store) CreateTenant(ctx context.Context, id uuid.UUID, name string) error {
	// tenant:exempt this creates the tenant row itself.
	const q = `INSERT INTO tenants (id, name) VALUES ($1, $2)`
	if _, err := s.q.Exec(ctx, q, id, name); err != nil {
		return fmt.Errorf("userdb: create tenant: %w", err)
	}
	return nil
}

// AddMembership implements userbus.Storer.
func (s *Store) AddMembership(ctx context.Context, m userbus.Membership) error {
	const q = `INSERT INTO memberships (tenant_id, user_id, role) VALUES ($1, $2, $3)
		ON CONFLICT (tenant_id, user_id) DO UPDATE SET role = EXCLUDED.role`
	if _, err := s.q.Exec(ctx, q, m.TenantID, m.UserID, string(m.Role)); err != nil {
		return fmt.Errorf("userdb: add membership: %w", err)
	}
	return nil
}

// Audit implements userbus.Storer.
func (s *Store) Audit(ctx context.Context, e auditbus.Event) error {
	return auditbus.New(auditdb.New(s.q)).Record(ctx, e)
}

// InTenant implements userbus.Storer.
func (s *Store) InTenant(ctx context.Context, tenantID uuid.UUID) error {
	tx, ok := s.q.(pgx.Tx)
	if !ok {
		return errors.New("userdb: InTenant needs WithinTx")
	}
	return sqldb.SetTenant(ctx, tx, tenantID)
}

// Memberships implements userbus.Storer.
func (s *Store) Memberships(ctx context.Context, userID uuid.UUID) ([]userbus.Membership, error) {
	// tenant:exempt lists the tenants of one user, keyed by the verified user id.
	const q = `SELECT m.tenant_id, t.name, m.user_id, m.role
		FROM memberships m JOIN tenants t ON t.id = m.tenant_id
		WHERE m.user_id = $1 ORDER BY t.name, m.tenant_id`
	var ms []userbus.Membership
	err := s.asUser(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, q, userID)
		if err != nil {
			return err
		}
		ms, err = pgx.CollectRows(rows, scanMembership)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("userdb: memberships: %w", err)
	}
	return ms, nil
}

// Membership implements userbus.Storer.
func (s *Store) Membership(ctx context.Context, tenantID, userID uuid.UUID) (userbus.Membership, error) {
	const q = `SELECT m.tenant_id, t.name, m.user_id, m.role
		FROM memberships m JOIN tenants t ON t.id = m.tenant_id
		WHERE m.tenant_id = $1 AND m.user_id = $2`
	var m userbus.Membership
	err := s.asUser(ctx, userID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, q, tenantID, userID)
		if err != nil {
			return err
		}
		m, err = pgx.CollectExactlyOneRow(rows, scanMembership)
		return err
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return userbus.Membership{}, userbus.ErrNotMember
	case err != nil:
		return userbus.Membership{}, fmt.Errorf("userdb: membership: %w", err)
	}
	return m, nil
}

// asUser runs fn where the policies show userID's own memberships, in the
// store's transaction or in a new one.
func (s *Store) asUser(ctx context.Context, userID uuid.UUID, fn func(pgx.Tx) error) error {
	run := func(tx pgx.Tx) error {
		if err := sqldb.SetUser(ctx, tx, userID); err != nil {
			return err
		}
		return fn(tx)
	}
	if tx, ok := s.q.(pgx.Tx); ok {
		return run(tx)
	}
	return pgx.BeginFunc(ctx, s.pool, run)
}

func scanMembership(row pgx.CollectableRow) (userbus.Membership, error) {
	var m userbus.Membership
	var role string
	err := row.Scan(&m.TenantID, &m.TenantName, &m.UserID, &role)
	m.Role = userbus.Role(role)
	return m, err
}
