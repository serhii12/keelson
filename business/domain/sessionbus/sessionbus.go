// Package sessionbus owns browser sessions and sign-in attempts. The database
// holds only token hashes, so a leaked backup cannot sign anyone in.
package sessionbus

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"
	"uuid"
)

// Errors returned by Business.
var (
	ErrNotFound = errors.New("session not found or expired")
	ErrNoLogin  = errors.New("sign-in attempt not found, used or expired")
)

// Session is a signed-in browser.
type Session struct {
	ID         uuid.UUID
	UserID     uuid.UUID
	TenantID   uuid.UUID
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
}

// LoginState is one OIDC sign-in attempt between /auth/login and /auth/callback.
type LoginState struct {
	StateHash   []byte
	BindingHash []byte
	Verifier    string
	Nonce       string
	ReturnTo    string
	CreatedAt   time.Time
}

// Storer is the persistence port.
type Storer interface {
	Create(ctx context.Context, s Session, tokenHash []byte) error
	QueryByTokenHash(ctx context.Context, tokenHash []byte) (Session, error)
	Touch(ctx context.Context, id uuid.UUID, at time.Time) error
	SetTenant(ctx context.Context, id, tenantID uuid.UUID) error
	Delete(ctx context.Context, tokenHash []byte) error
	SaveLogin(ctx context.Context, l LoginState) error
	ConsumeLogin(ctx context.Context, stateHash, bindingHash []byte, notBefore time.Time) (LoginState, error)
	DeleteExpired(ctx context.Context, now time.Time, idle time.Duration, loginTTL time.Duration) (int64, error)
}

// Config sets the lifetimes.
type Config struct {
	Idle     time.Duration
	Absolute time.Duration
	LoginTTL time.Duration
}

// Business is the session API.
type Business struct {
	store Storer
	cfg   Config
	now   func() time.Time
}

// New returns a Business.
func New(store Storer, cfg Config) *Business {
	return &Business{store: store, cfg: cfg, now: time.Now}
}

// Hash returns the SHA-256 of a token. Tokens have 256 random bits, so they
// need no salt or slow hash.
func Hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// NewToken returns a random 256-bit token, base64url encoded.
func NewToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never returns an error since Go 1.24
	return base64.RawURLEncoding.EncodeToString(b)
}

// Create starts a session and returns the token for the cookie.
func (b *Business) Create(ctx context.Context, userID, tenantID uuid.UUID) (string, Session, error) {
	now := b.now()
	s := Session{
		ID:         uuid.NewV7(),
		UserID:     userID,
		TenantID:   tenantID,
		CreatedAt:  now,
		LastSeenAt: now,
		ExpiresAt:  now.Add(b.cfg.Absolute),
	}
	token := NewToken()
	if err := b.store.Create(ctx, s, Hash(token)); err != nil {
		return "", Session{}, fmt.Errorf("session create: %w", err)
	}
	return token, s, nil
}

// Lookup returns the live session for token and slides the idle window.
func (b *Business) Lookup(ctx context.Context, token string) (Session, error) {
	s, err := b.store.QueryByTokenHash(ctx, Hash(token))
	if err != nil {
		return Session{}, err
	}

	now := b.now()
	if now.After(s.ExpiresAt) || now.Sub(s.LastSeenAt) > b.cfg.Idle {
		return Session{}, errors.Join(ErrNotFound, b.store.Delete(ctx, Hash(token)))
	}

	if now.Sub(s.LastSeenAt) > time.Minute {
		if err := b.store.Touch(ctx, s.ID, now); err != nil {
			return Session{}, fmt.Errorf("session touch: %w", err)
		}
		s.LastSeenAt = now
	}
	return s, nil
}

// SwitchTenant changes the active tenant. The caller checks membership first.
func (b *Business) SwitchTenant(ctx context.Context, id, tenantID uuid.UUID) error {
	return b.store.SetTenant(ctx, id, tenantID)
}

// Revoke ends the session for token.
func (b *Business) Revoke(ctx context.Context, token string) error {
	return b.store.Delete(ctx, Hash(token))
}

// SaveLogin records a sign-in attempt.
func (b *Business) SaveLogin(ctx context.Context, l LoginState) error {
	l.CreatedAt = b.now()
	return b.store.SaveLogin(ctx, l)
}

// ConsumeLogin returns and deletes the attempt in one statement, so a state
// value works only once.
func (b *Business) ConsumeLogin(ctx context.Context, stateHash, bindingHash []byte) (LoginState, error) {
	return b.store.ConsumeLogin(ctx, stateHash, bindingHash, b.now().Add(-b.cfg.LoginTTL))
}

// Sweep deletes expired sessions and attempts.
func (b *Business) Sweep(ctx context.Context) (int64, error) {
	return b.store.DeleteExpired(ctx, b.now(), b.cfg.Idle, b.cfg.LoginTTL)
}
