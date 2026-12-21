// Package auditbus records security events such as sign-in, sign-out, tenant
// switch and deletes. Audit rows never hold tokens or request bodies.
package auditbus

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/business/types/actor"
)

// Event is one audit record. TenantID and UserID are zero when unknown.
// UserID is the person whose rights the call used; Actor says who acted.
type Event struct {
	TenantID uuid.UUID
	UserID   uuid.UUID
	Actor    actor.Actor
	Action   string
	Outcome  string
	// Subject is the object the action changed, such as a user id.
	Subject   string
	IP        string
	UserAgent string
	TraceID   string
	At        time.Time
}

// Entry is a stored event with its id.
type Entry struct {
	ID uuid.UUID
	Event
}

// Filter narrows a query. A zero UserID means every user of the tenant.
type Filter struct {
	UserID    uuid.UUID
	ActorKind actor.Kind
}

// Storer is the persistence port.
type Storer interface {
	Insert(ctx context.Context, id uuid.UUID, e Event) error
	Query(ctx context.Context, tenantID uuid.UUID, f Filter, pg page.Page) ([]Entry, error)
}

// Business is the audit API.
type Business struct {
	store Storer
	now   func() time.Time
}

// New returns a Business.
func New(store Storer) *Business { return &Business{store: store, now: time.Now} }

// Query returns one page of the tenant's events, newest first, and the next cursor, if any.
func (b *Business) Query(ctx context.Context, tenantID uuid.UUID, f Filter, pg page.Page) ([]Entry, *page.Cursor, error) {
	want := pg.Limit
	pg.Limit++
	es, err := b.store.Query(ctx, tenantID, f, pg)
	if err != nil {
		return nil, nil, fmt.Errorf("query: %w", err)
	}
	if len(es) <= want {
		return es, nil, nil
	}
	es = es[:want]
	last := es[len(es)-1]
	return es, &page.Cursor{ID: last.ID.String(), Value: last.At.UTC().Format(time.RFC3339Nano)}, nil
}

// Record writes e. Callers log a failure instead of failing the request.
func (b *Business) Record(ctx context.Context, e Event) error {
	if e.At.IsZero() {
		e.At = b.now()
	}
	if e.Actor.Kind == "" {
		e.Actor.Kind = actor.Human
	}
	if len(e.UserAgent) > 256 {
		e.UserAgent = e.UserAgent[:256]
	}
	return b.store.Insert(ctx, uuid.NewV7(), e)
}
