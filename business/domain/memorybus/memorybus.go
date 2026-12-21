// Package memorybus keeps short notes for the agents of one person in one
// tenant. The person edits them, and each run reads them as data.
package memorybus

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"
	"unicode/utf8"
	"uuid"
)

// Limits of one person's notes. The table checks the name and value too.
const (
	MaxNotes = 50
	MaxName  = 64
	MaxValue = 500
)

// Errors returned by Business.
var (
	ErrNotFound = errors.New("memory note not found")
	ErrFull     = errors.New("memory is full")
	ErrName     = errors.New("name must be 1 to 64 lowercase letters, digits, - or _, starting with a letter or digit")
	ErrValue    = errors.New("value must be 1 to 500 characters")
)

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Note is one named note.
type Note struct {
	TenantID  uuid.UUID
	UserID    uuid.UUID
	Name      string
	Value     string
	UpdatedAt time.Time
}

// Storer is the persistence port. Every method is for one person in one tenant.
type Storer interface {
	Upsert(ctx context.Context, n Note) error
	Delete(ctx context.Context, tenantID, userID uuid.UUID, name string) error
	// QueryAfter returns notes in name order, starting after the name after.
	QueryAfter(ctx context.Context, tenantID, userID uuid.UUID, after string, limit int) ([]Note, error)
	// Recent returns the most recently changed notes first.
	Recent(ctx context.Context, tenantID, userID uuid.UUID, limit int) ([]Note, error)
	Count(ctx context.Context, tenantID, userID uuid.UUID) (int, error)
	Exists(ctx context.Context, tenantID, userID uuid.UUID, name string) (bool, error)
}

// Business is the memory API.
type Business struct {
	store Storer
	now   func() time.Time
}

// New returns a Business.
func New(store Storer) *Business { return &Business{store: store, now: time.Now} }

// Set creates or replaces a note. A new note fails with ErrFull when the person has MaxNotes.
func (b *Business) Set(ctx context.Context, n Note) (Note, error) {
	if !namePattern.MatchString(n.Name) {
		return Note{}, ErrName
	}
	if c := utf8.RuneCountInString(n.Value); c == 0 || c > MaxValue {
		return Note{}, ErrValue
	}
	exists, err := b.store.Exists(ctx, n.TenantID, n.UserID, n.Name)
	if err != nil {
		return Note{}, fmt.Errorf("set: %w", err)
	}
	if !exists {
		count, err := b.store.Count(ctx, n.TenantID, n.UserID)
		if err != nil {
			return Note{}, fmt.Errorf("set: %w", err)
		}
		if count >= MaxNotes {
			return Note{}, ErrFull
		}
	}
	n.UpdatedAt = b.now().UTC().Truncate(time.Microsecond)
	if err := b.store.Upsert(ctx, n); err != nil {
		return Note{}, fmt.Errorf("set: %w", err)
	}
	return n, nil
}

// Delete removes a note.
func (b *Business) Delete(ctx context.Context, tenantID, userID uuid.UUID, name string) error {
	return b.store.Delete(ctx, tenantID, userID, name)
}

// Query returns one page of notes in name order and the name to continue after, if any.
func (b *Business) Query(ctx context.Context, tenantID, userID uuid.UUID, after string, limit int) ([]Note, string, error) {
	ns, err := b.store.QueryAfter(ctx, tenantID, userID, after, limit+1)
	if err != nil {
		return nil, "", fmt.Errorf("query: %w", err)
	}
	if len(ns) <= limit {
		return ns, "", nil
	}
	ns = ns[:limit]
	return ns, ns[len(ns)-1].Name, nil
}

// Recent returns up to MaxNotes notes, the most recently changed first.
func (b *Business) Recent(ctx context.Context, tenantID, userID uuid.UUID) ([]Note, error) {
	return b.store.Recent(ctx, tenantID, userID, MaxNotes)
}
