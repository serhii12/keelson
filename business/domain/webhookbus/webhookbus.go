// Package webhookbus sends signed events to the URLs that a tenant
// subscribes. An event becomes one delivery job per subscription, in the
// same transaction as the change that caused it, so no event is lost or sent
// for a change that rolled back.
package webhookbus

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"time"
	"uuid"

	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/foundation/secret"
)

// DeliverJob is the job kind that sends one event to one subscription.
const DeliverJob = "webhook.deliver"

// Events a tenant can subscribe to.
const (
	RunFinished       = "agent_run.finished"
	ApprovalRequested = "agent_approval.requested"
)

// Events lists every event a subscription can name.
var Events = []string{ApprovalRequested, RunFinished}

// Errors returned by Business.
var (
	ErrNotFound = errors.New("webhook subscription not found")
	ErrExists   = errors.New("webhook subscription already exists")
	ErrURL      = errors.New("the URL must be https, with a host and no user info, at most 2048 characters")
	ErrEvents   = errors.New("events must name 1 or more known events, each once")
)

// Subscription is one URL that receives events. Secret is sealed.
type Subscription struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	URL       string
	Secret    []byte
	Events    []string
	CreatedBy uuid.UUID
	CreatedAt time.Time
}

// NewSubscription holds what Create needs.
type NewSubscription struct {
	URL       string
	Events    []string
	CreatedBy uuid.UUID
}

// Delivery is the payload of a DeliverJob. Body is fixed at publish time
// and kept as a string, because jsonb would reorder it; every retry sends
// the same bytes and the same event id.
type Delivery struct {
	SubscriptionID uuid.UUID `json:"subscription_id"`
	EventID        string    `json:"event_id"`
	Event          string    `json:"event"`
	Body           string    `json:"body"`
}

// Storer is the persistence port.
type Storer interface {
	Create(ctx context.Context, s Subscription) error
	Query(ctx context.Context, tenantID uuid.UUID, pg page.Page) ([]Subscription, error)
	QueryByID(ctx context.Context, tenantID, id uuid.UUID) (Subscription, error)
	Delete(ctx context.Context, tenantID, id uuid.UUID) error
	ForEvent(ctx context.Context, tenantID uuid.UUID, event string) ([]Subscription, error)
	EnqueueDelivery(ctx context.Context, tenantID uuid.UUID, d Delivery) error
}

// Business is the subscription API for one transaction.
type Business struct {
	store Storer
	box   *secret.Box
	now   func() time.Time
}

// New returns a Business. box seals the subscription secrets.
func New(store Storer, box *secret.Box) *Business {
	return &Business{store: store, box: box, now: time.Now}
}

// Create stores a subscription and returns it with its plain secret. The
// plain secret is never stored, so this is the only time anyone sees it.
func (b *Business) Create(ctx context.Context, tenantID uuid.UUID, ns NewSubscription) (Subscription, string, error) {
	if err := checkURL(ns.URL); err != nil {
		return Subscription{}, "", err
	}
	if err := checkEvents(ns.Events); err != nil {
		return Subscription{}, "", err
	}
	plain := "whsec_" + rand.Text()
	s := Subscription{
		ID: uuid.NewV7(), TenantID: tenantID, URL: ns.URL, Events: slices.Sorted(slices.Values(ns.Events)),
		CreatedBy: ns.CreatedBy, CreatedAt: b.now().UTC().Truncate(time.Microsecond),
	}
	s.Secret = b.box.Seal([]byte(plain), s.ID[:])
	if err := b.store.Create(ctx, s); err != nil {
		return Subscription{}, "", fmt.Errorf("create: %w", err)
	}
	return s, plain, nil
}

// Query returns one page of subscriptions, newest first, and the next cursor, if any.
func (b *Business) Query(ctx context.Context, tenantID uuid.UUID, pg page.Page) ([]Subscription, *page.Cursor, error) {
	want := pg.Limit
	pg.Limit++
	ss, err := b.store.Query(ctx, tenantID, pg)
	if err != nil {
		return nil, nil, fmt.Errorf("query: %w", err)
	}
	if len(ss) <= want {
		return ss, nil, nil
	}
	ss = ss[:want]
	last := ss[len(ss)-1]
	return ss, &page.Cursor{ID: last.ID.String(), Value: last.CreatedAt.Format(time.RFC3339Nano)}, nil
}

// Delete removes a subscription. Deliveries already queued for it are dropped.
func (b *Business) Delete(ctx context.Context, tenantID, id uuid.UUID) error {
	return b.store.Delete(ctx, tenantID, id)
}

// Secret opens the plain secret of s.
func (b *Business) Secret(s Subscription) ([]byte, error) { return b.box.Open(s.Secret, s.ID[:]) }

// Publish queues event for every subscription to it in the tenant. Give it a
// store on the caller's transaction.
func Publish[T any](ctx context.Context, store Storer, tenantID uuid.UUID, event string, data T) error {
	subs, err := store.ForEvent(ctx, tenantID, event)
	if err != nil || len(subs) == 0 {
		return err
	}
	id := uuid.NewV7().String()
	body, err := json.Marshal(envelope[T]{ID: id, Type: event, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Data: data})
	if err != nil {
		return fmt.Errorf("publish %s: %w", event, err)
	}
	for _, s := range subs {
		d := Delivery{SubscriptionID: s.ID, EventID: id, Event: event, Body: string(body)}
		if err := store.EnqueueDelivery(ctx, tenantID, d); err != nil {
			return fmt.Errorf("publish %s: %w", event, err)
		}
	}
	return nil
}

// envelope is the body every receiver gets.
type envelope[T any] struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	CreatedAt string `json:"created_at"`
	Data      T      `json:"data"`
}

func checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return ErrURL
	}
	return nil
}

func checkEvents(events []string) error {
	if len(events) == 0 || len(events) > len(Events) {
		return ErrEvents
	}
	for i, e := range events {
		if !slices.Contains(Events, e) || slices.Contains(events[:i], e) {
			return ErrEvents
		}
	}
	return nil
}
