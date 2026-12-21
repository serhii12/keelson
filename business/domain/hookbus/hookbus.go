// Package hookbus records inbound webhook events by provider event id, so a
// provider's retry of the same event is seen as a duplicate.
package hookbus

import (
	"context"
	"fmt"
)

// Storer is the persistence port.
type Storer interface {
	// Insert records the event and reports false when it was already there.
	Insert(ctx context.Context, source, eventID string) (bool, error)
}

// Business is the inbound webhook API.
type Business struct {
	store Storer
}

// New returns a Business.
func New(store Storer) *Business { return &Business{store: store} }

// Accept records the event and reports whether it is new.
func (b *Business) Accept(ctx context.Context, source, eventID string) (bool, error) {
	fresh, err := b.store.Insert(ctx, source, eventID)
	if err != nil {
		return false, fmt.Errorf("accept: %w", err)
	}
	return fresh, nil
}
