// Package hookdb is the Postgres adapter for hookbus.Storer.
package hookdb

import (
	"context"
	"fmt"

	"github.com/serhii12/keelson/business/sdk/sqldb"
)

// Store implements hookbus.Storer.
type Store struct {
	q sqldb.Querier
}

// New returns a Store on q.
func New(q sqldb.Querier) *Store { return &Store{q: q} }

// Insert implements hookbus.Storer.
func (s *Store) Insert(ctx context.Context, source, eventID string) (bool, error) {
	// tenant:exempt dedupe runs before the event is mapped to a tenant.
	const q = `INSERT INTO webhook_events (source, event_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`
	tag, err := s.q.Exec(ctx, q, source, eventID)
	if err != nil {
		return false, fmt.Errorf("hookdb: insert: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
