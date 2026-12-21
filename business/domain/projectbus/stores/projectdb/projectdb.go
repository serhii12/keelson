// Package projectdb is the Postgres adapter for projectbus.Storer. Each query
// filters on tenant_id even under Row-Level Security, to use the tenant-leading indexes.
package projectdb

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/serhii12/keelson/business/domain/projectbus"
	"github.com/serhii12/keelson/business/sdk/order"
	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/business/types/name"
)

// Store implements projectbus.Storer.
type Store struct {
	q sqldb.Querier
}

// New returns a Store on q, which is normally the request transaction.
func New(q sqldb.Querier) *Store { return &Store{q: q} }

const columns = `id, tenant_id, owner_id, name, description, created_at, updated_at, version`

// Create implements projectbus.Storer.
func (s *Store) Create(ctx context.Context, p projectbus.Project) error {
	const q = `INSERT INTO projects (id, tenant_id, owner_id, name, description, created_at, updated_at, version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`
	_, err := s.q.Exec(ctx, q, p.ID, p.TenantID, p.OwnerID, p.Name.String(), p.Description, p.CreatedAt, p.UpdatedAt, p.Version)
	if err != nil {
		return fmt.Errorf("projectdb: create: %w", sqldb.Duplicate(err, projectbus.ErrExists))
	}
	return nil
}

// Update implements projectbus.Storer.
func (s *Store) Update(ctx context.Context, p projectbus.Project, expectVersion int) error {
	const q = `UPDATE projects SET name = $3, description = $4, updated_at = $5, version = version + 1
		WHERE tenant_id = $1 AND id = $2 AND version = $6`
	tag, err := s.q.Exec(ctx, q, p.TenantID, p.ID, p.Name.String(), p.Description, p.UpdatedAt, expectVersion)
	if err != nil {
		return fmt.Errorf("projectdb: update: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return projectbus.ErrVersionConflict
	}
	return nil
}

// Delete implements projectbus.Storer.
func (s *Store) Delete(ctx context.Context, tenantID, id uuid.UUID) error {
	const q = `DELETE FROM projects WHERE tenant_id = $1 AND id = $2`
	tag, err := s.q.Exec(ctx, q, tenantID, id)
	if err != nil {
		return fmt.Errorf("projectdb: delete: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return projectbus.ErrNotFound
	}
	return nil
}

// QueryByID implements projectbus.Storer.
func (s *Store) QueryByID(ctx context.Context, tenantID, id uuid.UUID) (projectbus.Project, error) {
	const q = `SELECT ` + columns + ` FROM projects WHERE tenant_id = $1 AND id = $2`
	rows, err := s.q.Query(ctx, q, tenantID, id)
	if err != nil {
		return projectbus.Project{}, fmt.Errorf("projectdb: query by id: %w", err)
	}
	p, err := pgx.CollectExactlyOneRow(rows, scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return projectbus.Project{}, projectbus.ErrNotFound
	}
	return p, err
}

var orderByFields = map[string]struct{ col, cast string }{
	projectbus.OrderByCreated: {"created_at", "timestamptz"},
	projectbus.OrderByName:    {"name", "text"},
}

// Query implements projectbus.Storer.
func (s *Store) Query(ctx context.Context, tenantID uuid.UUID, f projectbus.Filter, o order.By, pg page.Page) ([]projectbus.Project, error) {
	ord, ok := orderByFields[o.Field]
	if !ok {
		return nil, fmt.Errorf("projectdb: unknown order field %q", o.Field)
	}
	dir, cmp := "ASC", ">"
	if o.Desc {
		dir, cmp = "DESC", "<"
	}

	var b strings.Builder
	args := []any{tenantID}
	b.WriteString(`SELECT ` + columns + ` FROM projects WHERE tenant_id = $1`)

	if f.NameContains != "" {
		args = append(args, "%"+escapeLike(f.NameContains)+"%")
		fmt.Fprintf(&b, ` AND name ILIKE $%d ESCAPE '\'`, len(args))
	}
	if !pg.Cursor.IsZero() {
		id, err := uuid.Parse(pg.Cursor.ID)
		if err != nil {
			return nil, fmt.Errorf("projectdb: cursor id: %w", err)
		}
		args = append(args, pg.Cursor.Value, id)
		fmt.Fprintf(&b, ` AND (%s, id) %s ($%d::%s, $%d)`, ord.col, cmp, len(args)-1, ord.cast, len(args))
	}

	args = append(args, pg.Limit)
	fmt.Fprintf(&b, ` ORDER BY %s %s, id %s LIMIT $%d`, ord.col, dir, dir, len(args))

	rows, err := s.q.Query(ctx, b.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("projectdb: query: %w", err)
	}
	return pgx.CollectRows(rows, scan)
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func scan(row pgx.CollectableRow) (projectbus.Project, error) {
	var p projectbus.Project
	var n string
	err := row.Scan(&p.ID, &p.TenantID, &p.OwnerID, &n, &p.Description, &p.CreatedAt, &p.UpdatedAt, &p.Version)
	if err != nil {
		return projectbus.Project{}, err
	}
	p.Name, err = name.Parse(n)
	return p, err
}

// Overview implements projectbus.Storer.
func (s *Store) Overview(ctx context.Context, tenantID, ownerID uuid.UUID, since time.Time) (projectbus.Overview, error) {
	const q = `SELECT count(*), count(*) FILTER (WHERE owner_id = $2), count(*) FILTER (WHERE updated_at >= $3)
		FROM projects WHERE tenant_id = $1`
	var o projectbus.Overview
	if err := s.q.QueryRow(ctx, q, tenantID, ownerID, since).Scan(&o.Total, &o.Mine, &o.ChangedSince); err != nil {
		return projectbus.Overview{}, fmt.Errorf("projectdb: overview: %w", err)
	}
	return o, nil
}
