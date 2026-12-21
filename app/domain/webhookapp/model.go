package webhookapp

import (
	"encoding/json/v2"
	"time"

	"github.com/serhii12/keelson/business/domain/webhookbus"
	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/foundation/web"
)

// Subscription is the wire type. The secret never appears here.
type Subscription struct {
	ID        string   `json:"id"`
	URL       string   `json:"url"`
	Events    []string `json:"events"`
	CreatedAt string   `json:"created_at"`
}

func toAppSubscription(s webhookbus.Subscription) Subscription {
	return Subscription{ID: s.ID.String(), URL: s.URL, Events: s.Events, CreatedAt: s.CreatedAt.UTC().Format(time.RFC3339Nano)}
}

// CreatedSubscription is a new subscription with its signing secret.
type CreatedSubscription struct {
	ID        string   `json:"id"`
	URL       string   `json:"url"`
	Events    []string `json:"events"`
	CreatedAt string   `json:"created_at"`
	Secret    string   `json:"secret" doc:"Shown once. Verify the Webhook-Signature header with it."`
}

// SubscriptionPage is one page of subscriptions.
type SubscriptionPage struct {
	Items      []Subscription `json:"items"`
	NextCursor string         `json:"next_cursor,omitempty" doc:"Send it as cursor to read the next page."`
	HasMore    bool           `json:"has_more"`
}

// Encode implements web.Encoder.
func (p SubscriptionPage) Encode() ([]byte, string, error) {
	data, err := json.Marshal(p)
	return data, web.JSONContentType, err
}

// NewSubscription is the create request.
type NewSubscription struct {
	URL    string   `json:"url" schema:"minLength=9,maxLength=2048,format=uri" doc:"https URL that receives the events."`
	Events []string `json:"events" schema:"maxItems=2,enum=agent_approval.requested|agent_run.finished"`
}

// ListSubscriptions is the list input. Zero values take the defaults.
type ListSubscriptions struct {
	Limit  int    `json:"limit,omitzero" schema:"minimum=1,maximum=100,default=20"`
	Cursor string `json:"cursor,omitzero" schema:"maxLength=512" doc:"next_cursor from the previous page."`
}

func (l ListSubscriptions) parse() (page.Page, error) {
	var fe web.FieldErrors
	pg, err := page.ParseTime("", l.Cursor)
	if err != nil {
		fe.Add("cursor", err.Error())
	}
	switch {
	case l.Limit < 0 || l.Limit > page.MaxLimit:
		fe.Add("limit", "must be a number from 1 to 100")
	case l.Limit > 0:
		pg.Limit = l.Limit
	}
	return pg, fe.Err()
}

// Validate checks every field.
func (l ListSubscriptions) Validate() error {
	_, err := l.parse()
	return err
}

// SubscriptionRef names one subscription.
type SubscriptionRef struct {
	ID string `json:"id" schema:"format=uuid,maxLength=36" doc:"Subscription id from list_webhook_subscriptions."`
}

// Deleted is the result of a delete.
type Deleted struct {
	ID string `json:"id"`
}
