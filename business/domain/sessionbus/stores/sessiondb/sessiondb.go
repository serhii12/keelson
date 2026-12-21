// Package sessiondb is the Postgres adapter for sessionbus.Storer.
package sessiondb

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/serhii12/keelson/business/domain/sessionbus"
	"github.com/serhii12/keelson/business/sdk/sqldb"
)

// Store implements sessionbus.Storer.
type Store struct {
	q sqldb.Querier
}

// New returns a Store.
func New(q sqldb.Querier) *Store { return &Store{q: q} }

// Create implements sessionbus.Storer.
func (s *Store) Create(ctx context.Context, sess sessionbus.Session, tokenHash []byte) error {
	const q = `INSERT INTO sessions (id, token_hash, user_id, tenant_id, created_at, last_seen_at, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`
	_, err := s.q.Exec(ctx, q, sess.ID, tokenHash, sess.UserID, sess.TenantID, sess.CreatedAt, sess.LastSeenAt, sess.ExpiresAt)
	if err != nil {
		return fmt.Errorf("sessiondb: create: %w", err)
	}
	return nil
}

// QueryByTokenHash implements sessionbus.Storer.
func (s *Store) QueryByTokenHash(ctx context.Context, tokenHash []byte) (sessionbus.Session, error) {
	// tenant:exempt the session is how the tenant becomes known.
	const q = `SELECT s.id, s.user_id, s.tenant_id, s.created_at, s.last_seen_at, s.expires_at
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND NOT u.disabled`
	var sess sessionbus.Session
	err := s.q.QueryRow(ctx, q, tokenHash).Scan(&sess.ID, &sess.UserID, &sess.TenantID, &sess.CreatedAt, &sess.LastSeenAt, &sess.ExpiresAt)
	if err != nil {
		if errors.Is(sqldb.MapError(err), sqldb.ErrNotFound) {
			return sessionbus.Session{}, sessionbus.ErrNotFound
		}
		return sessionbus.Session{}, fmt.Errorf("sessiondb: query: %w", err)
	}
	return sess, nil
}

// Touch implements sessionbus.Storer.
func (s *Store) Touch(ctx context.Context, id uuid.UUID, at time.Time) error {
	// tenant:exempt keyed by the session id from the verified token hash.
	const q = `UPDATE sessions SET last_seen_at = $2 WHERE id = $1`
	_, err := s.q.Exec(ctx, q, id, at)
	return err
}

// SetTenant implements sessionbus.Storer.
func (s *Store) SetTenant(ctx context.Context, id, tenantID uuid.UUID) error {
	const q = `UPDATE sessions SET tenant_id = $2 WHERE id = $1`
	_, err := s.q.Exec(ctx, q, id, tenantID)
	return err
}

// Delete implements sessionbus.Storer.
func (s *Store) Delete(ctx context.Context, tokenHash []byte) error {
	// tenant:exempt keyed by the token hash the browser presented.
	const q = `DELETE FROM sessions WHERE token_hash = $1`
	_, err := s.q.Exec(ctx, q, tokenHash)
	return err
}

// SaveLogin implements sessionbus.Storer.
func (s *Store) SaveLogin(ctx context.Context, l sessionbus.LoginState) error {
	// tenant:exempt sign-in happens before any tenant is known.
	const q = `INSERT INTO login_states (state_hash, binding_hash, verifier, nonce, return_to, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)`
	_, err := s.q.Exec(ctx, q, l.StateHash, l.BindingHash, l.Verifier, l.Nonce, l.ReturnTo, l.CreatedAt)
	if err != nil {
		return fmt.Errorf("sessiondb: save login: %w", err)
	}
	return nil
}

// ConsumeLogin implements sessionbus.Storer.
func (s *Store) ConsumeLogin(ctx context.Context, stateHash, bindingHash []byte, notBefore time.Time) (sessionbus.LoginState, error) {
	// tenant:exempt sign-in happens before any tenant is known.
	const q = `DELETE FROM login_states
		WHERE state_hash = $1 AND binding_hash = $2 AND created_at >= $3
		RETURNING state_hash, binding_hash, verifier, nonce, return_to, created_at`
	var l sessionbus.LoginState
	err := s.q.QueryRow(ctx, q, stateHash, bindingHash, notBefore).
		Scan(&l.StateHash, &l.BindingHash, &l.Verifier, &l.Nonce, &l.ReturnTo, &l.CreatedAt)
	if err != nil {
		if errors.Is(sqldb.MapError(err), sqldb.ErrNotFound) {
			return sessionbus.LoginState{}, sessionbus.ErrNoLogin
		}
		return sessionbus.LoginState{}, fmt.Errorf("sessiondb: consume login: %w", err)
	}
	return l, nil
}

// DeleteExpired implements sessionbus.Storer.
func (s *Store) DeleteExpired(ctx context.Context, now time.Time, idle, loginTTL time.Duration) (int64, error) {
	// tenant:exempt platform housekeeping across every tenant.
	const qs = `DELETE FROM sessions WHERE expires_at < $1 OR last_seen_at < $2`
	t1, err := s.q.Exec(ctx, qs, now, now.Add(-idle))
	if err != nil {
		return 0, err
	}
	// tenant:exempt platform housekeeping; attempts have no tenant.
	const ql = `DELETE FROM login_states WHERE created_at < $1`
	t2, err := s.q.Exec(ctx, ql, now.Add(-loginTTL))
	if err != nil {
		return 0, err
	}
	return t1.RowsAffected() + t2.RowsAffected(), nil
}
