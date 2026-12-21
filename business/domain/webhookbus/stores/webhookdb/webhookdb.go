// Package webhookdb is the Postgres adapter for webhookbus.Storer.
package webhookdb

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/serhii12/keelson/business/domain/webhookbus"
	"github.com/serhii12/keelson/business/sdk/jobs"
	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/business/sdk/sqldb"
)

// Store implements webhookbus.Storer.
type Store struct {
	q sqldb.Querier
}

// New returns a Store on q, which is normally a tenant transaction.
func New(q sqldb.Querier) *Store { return &Store{q: q} }

const columns = `id, tenant_id, url, secret, events, created_by, created_at`

// Create implements webhookbus.Storer.
func (s *Store) Create(ctx context.Context, sub webhookbus.Subscription) error {
	const q = `INSERT INTO webhook_subscriptions (` + columns + `) VALUES ($1, $2, $3, $4, $5, $6, $7)`
	if _, err := s.q.Exec(ctx, q, sub.ID, sub.TenantID, sub.URL, sub.Secret, sub.Events, sub.CreatedBy, sub.CreatedAt); err != nil {
		return fmt.Errorf("webhookdb: create: %w", sqldb.Duplicate(err, webhookbus.ErrExists))
	}
	return nil
}

// Query implements webhookbus.Storer.
func (s *Store) Query(ctx context.Context, tenantID uuid.UUID, pg page.Page) ([]webhookbus.Subscription, error) {
	args := []any{tenantID}
	q := `SELECT ` + columns + ` FROM webhook_subscriptions WHERE tenant_id = $1`
	if !pg.Cursor.IsZero() {
		id, err := uuid.Parse(pg.Cursor.ID)
		if err != nil {
			return nil, fmt.Errorf("webhookdb: cursor id: %w", err)
		}
		args = append(args, pg.Cursor.Value, id)
		q += ` AND (created_at, id) < ($2::timestamptz, $3)`
	}
	args = append(args, pg.Limit)
	q += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d`, len(args))

	rows, err := s.q.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("webhookdb: query: %w", err)
	}
	return pgx.CollectRows(rows, scan)
}

// QueryByID implements webhookbus.Storer.
func (s *Store) QueryByID(ctx context.Context, tenantID, id uuid.UUID) (webhookbus.Subscription, error) {
	rows, err := s.q.Query(ctx, `SELECT `+columns+` FROM webhook_subscriptions WHERE tenant_id = $1 AND id = $2`, tenantID, id)
	if err != nil {
		return webhookbus.Subscription{}, fmt.Errorf("webhookdb: query by id: %w", err)
	}
	sub, err := pgx.CollectExactlyOneRow(rows, scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return webhookbus.Subscription{}, webhookbus.ErrNotFound
	}
	return sub, err
}

// Delete implements webhookbus.Storer.
func (s *Store) Delete(ctx context.Context, tenantID, id uuid.UUID) error {
	tag, err := s.q.Exec(ctx, `DELETE FROM webhook_subscriptions WHERE tenant_id = $1 AND id = $2`, tenantID, id)
	if err != nil {
		return fmt.Errorf("webhookdb: delete: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return webhookbus.ErrNotFound
	}
	return nil
}

// ForEvent implements webhookbus.Storer.
func (s *Store) ForEvent(ctx context.Context, tenantID uuid.UUID, event string) ([]webhookbus.Subscription, error) {
	rows, err := s.q.Query(ctx, `SELECT `+columns+` FROM webhook_subscriptions WHERE tenant_id = $1 AND $2 = ANY(events)`, tenantID, event)
	if err != nil {
		return nil, fmt.Errorf("webhookdb: for event: %w", err)
	}
	return pgx.CollectRows(rows, scan)
}

// EnqueueDelivery implements webhookbus.Storer on the same transaction.
func (s *Store) EnqueueDelivery(ctx context.Context, tenantID uuid.UUID, d webhookbus.Delivery) error {
	return jobs.Enqueue(ctx, s.q, tenantID, webhookbus.DeliverJob, d, time.Now())
}

func scan(row pgx.CollectableRow) (webhookbus.Subscription, error) {
	var sub webhookbus.Subscription
	err := row.Scan(&sub.ID, &sub.TenantID, &sub.URL, &sub.Secret, &sub.Events, &sub.CreatedBy, &sub.CreatedAt)
	return sub, err
}
