// Package deliverer sends queued webhook deliveries. The send runs outside
// any transaction, so a slow receiver never holds a database connection.
package deliverer

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/attribute"

	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/domain/auditbus/stores/auditdb"
	"github.com/serhii12/keelson/business/domain/webhookbus"
	"github.com/serhii12/keelson/business/domain/webhookbus/stores/webhookdb"
	"github.com/serhii12/keelson/business/sdk/jobs"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/business/types/actor"
	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/secret"
)

// ClientID names the deliverer in audit rows.
const ClientID = "webhook-deliverer"

// Sender posts one signed event. foundation/webhook.Sender implements it.
type Sender interface {
	Send(ctx context.Context, target string, secret []byte, id, event string, body []byte) error
}

// Deliverer handles webhookbus.DeliverJob jobs.
type Deliverer struct {
	pool *pgxpool.Pool
	box  *secret.Box
	send Sender
}

// New returns a Deliverer. box must be the one that sealed the secrets.
func New(pool *pgxpool.Pool, box *secret.Box, send Sender) *Deliverer {
	return &Deliverer{pool: pool, box: box, send: send}
}

// Handle sends one delivery and returns an error to retry with backoff. A
// deleted subscription drops the delivery. The last failed attempt records
// an audit row, and the job goes dead.
func (d *Deliverer) Handle(ctx context.Context, j jobs.Job) error {
	var del webhookbus.Delivery
	if err := json.Unmarshal(j.Payload, &del); err != nil {
		return jobs.Permanent(fmt.Errorf("webhook delivery payload: %w", err))
	}
	otel.AddEvent(ctx, attribute.String("app.webhook.event", del.Event), attribute.String("app.webhook.subscription_id", del.SubscriptionID.String()))

	var sub webhookbus.Subscription
	err := sqldb.InTenantTx(ctx, d.pool, j.TenantID, func(tx pgx.Tx) error {
		var err error
		sub, err = webhookdb.New(tx).QueryByID(ctx, j.TenantID, del.SubscriptionID)
		return err
	})
	if errors.Is(err, webhookbus.ErrNotFound) {
		otel.AddEvent(ctx, attribute.String("app.webhook.result", "dropped"))
		return nil
	}
	if err != nil {
		return err
	}
	plain, err := d.box.Open(sub.Secret, sub.ID[:])
	if err != nil {
		return d.failed(ctx, j, err)
	}

	if err := d.send.Send(ctx, sub.URL, plain, del.EventID, del.Event, []byte(del.Body)); err != nil {
		return d.failed(ctx, j, err)
	}
	otel.AddEvent(ctx, attribute.String("app.webhook.result", "delivered"))
	return nil
}

func (d *Deliverer) failed(ctx context.Context, j jobs.Job, cause error) error {
	otel.AddEvent(ctx, attribute.String("app.webhook.result", "failed"))
	if !j.LastAttempt() {
		return cause
	}
	err := sqldb.InTenantTx(ctx, d.pool, j.TenantID, func(tx pgx.Tx) error {
		return auditbus.New(auditdb.New(tx)).Record(ctx, auditbus.Event{
			TenantID: j.TenantID, UserID: uuid.Nil(), Actor: actor.Actor{Kind: actor.Service, ClientID: ClientID},
			Action: "webhook.delivery", Outcome: "dead", TraceID: otel.TraceID(ctx),
		})
	})
	return errors.Join(cause, err)
}
