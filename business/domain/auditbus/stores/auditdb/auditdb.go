// Package auditdb is the Postgres adapter for auditbus.Storer.
package auditdb

import (
	"context"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/business/types/actor"
)

// Store implements auditbus.Storer.
type Store struct {
	q sqldb.Querier
}

// New returns a Store.
func New(q sqldb.Querier) *Store { return &Store{q: q} }

// Insert implements auditbus.Storer.
func (s *Store) Insert(ctx context.Context, id uuid.UUID, e auditbus.Event) error {
	const insertSQL = `INSERT INTO audit_events (id, tenant_id, user_id, action, outcome, ip, user_agent, trace_id, created_at,
		actor_kind, client_id, agent_run_id, subject)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`
	insert := func(q sqldb.Querier) error {
		_, err := q.Exec(ctx, insertSQL, id, nullable(e.TenantID), nullable(e.UserID), e.Action, e.Outcome, e.IP, e.UserAgent, e.TraceID, e.At,
			string(e.Actor.Kind), e.Actor.ClientID, nullable(e.Actor.AgentRunID), e.Subject)
		return err
	}
	var err error
	// On the pool, outside a request transaction, the write gets its own
	// transaction in the event's tenant, which the policy requires.
	if pool, ok := s.q.(*pgxpool.Pool); ok && e.TenantID != uuid.Nil() {
		err = sqldb.InTenantTx(ctx, pool, e.TenantID, func(tx pgx.Tx) error { return insert(tx) })
	} else {
		err = insert(s.q)
	}
	if err != nil {
		return fmt.Errorf("auditdb: insert: %w", err)
	}
	return nil
}

// Query implements auditbus.Storer.
func (s *Store) Query(ctx context.Context, tenantID uuid.UUID, f auditbus.Filter, pg page.Page) ([]auditbus.Entry, error) {
	args := []any{tenantID}
	q := `SELECT id, tenant_id, user_id, action, outcome, created_at, actor_kind, client_id, agent_run_id, subject
		FROM audit_events WHERE tenant_id = $1`
	if f.UserID != uuid.Nil() {
		args = append(args, f.UserID)
		q += fmt.Sprintf(` AND user_id = $%d`, len(args))
	}
	if f.ActorKind != "" {
		args = append(args, string(f.ActorKind))
		q += fmt.Sprintf(` AND actor_kind = $%d`, len(args))
	}
	if !pg.Cursor.IsZero() {
		id, err := uuid.Parse(pg.Cursor.ID)
		if err != nil {
			return nil, fmt.Errorf("auditdb: cursor id: %w", err)
		}
		args = append(args, pg.Cursor.Value, id)
		q += fmt.Sprintf(` AND (created_at, id) < ($%d::timestamptz, $%d)`, len(args)-1, len(args))
	}
	args = append(args, pg.Limit)
	q += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d`, len(args))

	rows, err := s.q.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("auditdb: query: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (auditbus.Entry, error) {
		var e auditbus.Entry
		var tenant, user, run *uuid.UUID
		var kind string
		err := row.Scan(&e.ID, &tenant, &user, &e.Action, &e.Outcome, &e.At, &kind, &e.Actor.ClientID, &run, &e.Subject)
		e.TenantID, e.UserID, e.Actor.AgentRunID = deref(tenant), deref(user), deref(run)
		e.Actor.Kind = actor.Kind(kind)
		return e, err
	})
}

func deref(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil()
	}
	return *id
}

func nullable(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil() {
		return nil
	}
	return &id
}
