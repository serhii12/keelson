// Package memorydb is the Postgres adapter for memorybus.Storer. Each query
// filters on tenant_id and user_id: Row-Level Security keeps tenants apart,
// and the user filter keeps one person's notes from another.
package memorydb

import (
	"context"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/serhii12/keelson/business/domain/memorybus"
	"github.com/serhii12/keelson/business/sdk/sqldb"
)

// Store implements memorybus.Storer.
type Store struct {
	q sqldb.Querier
}

// New returns a Store on q, which is normally a tenant transaction.
func New(q sqldb.Querier) *Store { return &Store{q: q} }

const columns = `tenant_id, user_id, name, value, updated_at`

// Upsert implements memorybus.Storer.
func (s *Store) Upsert(ctx context.Context, n memorybus.Note) error {
	const q = `INSERT INTO agent_memory (` + columns + `) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (tenant_id, user_id, name) DO UPDATE SET value = EXCLUDED.value, updated_at = EXCLUDED.updated_at`
	if _, err := s.q.Exec(ctx, q, n.TenantID, n.UserID, n.Name, n.Value, n.UpdatedAt); err != nil {
		return fmt.Errorf("memorydb: upsert: %w", err)
	}
	return nil
}

// Delete implements memorybus.Storer.
func (s *Store) Delete(ctx context.Context, tenantID, userID uuid.UUID, name string) error {
	const q = `DELETE FROM agent_memory WHERE tenant_id = $1 AND user_id = $2 AND name = $3`
	tag, err := s.q.Exec(ctx, q, tenantID, userID, name)
	if err != nil {
		return fmt.Errorf("memorydb: delete: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return memorybus.ErrNotFound
	}
	return nil
}

// QueryAfter implements memorybus.Storer.
func (s *Store) QueryAfter(ctx context.Context, tenantID, userID uuid.UUID, after string, limit int) ([]memorybus.Note, error) {
	const q = `SELECT ` + columns + ` FROM agent_memory WHERE tenant_id = $1 AND user_id = $2 AND name > $3 ORDER BY name LIMIT $4`
	rows, err := s.q.Query(ctx, q, tenantID, userID, after, limit)
	if err != nil {
		return nil, fmt.Errorf("memorydb: query: %w", err)
	}
	return pgx.CollectRows(rows, scan)
}

// Recent implements memorybus.Storer.
func (s *Store) Recent(ctx context.Context, tenantID, userID uuid.UUID, limit int) ([]memorybus.Note, error) {
	const q = `SELECT ` + columns + ` FROM agent_memory WHERE tenant_id = $1 AND user_id = $2 ORDER BY updated_at DESC, name LIMIT $3`
	rows, err := s.q.Query(ctx, q, tenantID, userID, limit)
	if err != nil {
		return nil, fmt.Errorf("memorydb: recent: %w", err)
	}
	return pgx.CollectRows(rows, scan)
}

// Count implements memorybus.Storer.
func (s *Store) Count(ctx context.Context, tenantID, userID uuid.UUID) (int, error) {
	const q = `SELECT count(*) FROM agent_memory WHERE tenant_id = $1 AND user_id = $2`
	var n int
	if err := s.q.QueryRow(ctx, q, tenantID, userID).Scan(&n); err != nil {
		return 0, fmt.Errorf("memorydb: count: %w", err)
	}
	return n, nil
}

// Exists implements memorybus.Storer.
func (s *Store) Exists(ctx context.Context, tenantID, userID uuid.UUID, name string) (bool, error) {
	const q = `SELECT EXISTS (SELECT 1 FROM agent_memory WHERE tenant_id = $1 AND user_id = $2 AND name = $3)`
	var ok bool
	if err := s.q.QueryRow(ctx, q, tenantID, userID, name).Scan(&ok); err != nil {
		return false, fmt.Errorf("memorydb: exists: %w", err)
	}
	return ok, nil
}

func scan(row pgx.CollectableRow) (memorybus.Note, error) {
	var n memorybus.Note
	err := row.Scan(&n.TenantID, &n.UserID, &n.Name, &n.Value, &n.UpdatedAt)
	return n, err
}
