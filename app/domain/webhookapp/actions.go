package webhookapp

import (
	"context"
	"errors"
	"uuid"

	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/domain/auditbus/stores/auditdb"
	"github.com/serhii12/keelson/business/domain/webhookbus"
	"github.com/serhii12/keelson/business/domain/webhookbus/stores/webhookdb"
	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/business/types/scope"
	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/secret"
)

type actions struct {
	create *action.Action[NewSubscription, CreatedSubscription]
	list   *action.Action[ListSubscriptions, SubscriptionPage]
	delete *action.Action[SubscriptionRef, Deleted]
}

// Actions returns the webhook subscription actions. box seals the secrets.
func Actions(box *secret.Box) []action.Def {
	a := newActions(box)
	return []action.Def{a.create, a.list, a.delete}
}

var errNotFound = action.Fail(action.NotFound, "Webhook subscription not found.", "List webhook subscriptions to find a valid id.")

func newActions(box *secret.Box) actions {
	bus := func(c action.Caller) *webhookbus.Business { return webhookbus.New(webhookdb.New(c.Q), box) }
	return actions{
		create: &action.Action[NewSubscription, CreatedSubscription]{
			Name: "create_webhook_subscription", Title: "Create a webhook subscription", Toolset: "admin", Admin: true,
			Class: action.Create, Risk: action.Risk{Stakes: action.High, Reversible: true}, Scope: scope.Webhooks,
			SecretOutput: true, Next: []string{"list_webhook_subscriptions"},
			Pattern: `Notify a URL when runs finish: create_webhook_subscription {"url":"https://example.com/hooks","events":["agent_run.finished"]}`,
			Description: "Send signed agent events to an https URL. The response holds the signing secret once; " +
				"store it, because it is never shown again. Tenant admins only.",
			Run: func(ctx context.Context, c action.Caller, in NewSubscription) (CreatedSubscription, error) {
				s, plain, err := bus(c).Create(ctx, c.TenantID, webhookbus.NewSubscription{URL: in.URL, Events: in.Events, CreatedBy: c.UserID})
				switch {
				case errors.Is(err, webhookbus.ErrURL):
					return CreatedSubscription{}, action.Fail(action.InvalidArgument, err.Error(), "Send a public https URL.")
				case errors.Is(err, webhookbus.ErrEvents):
					return CreatedSubscription{}, action.Fail(action.InvalidArgument, err.Error(), "Send events from the enum in the input schema.")
				case err != nil:
					return CreatedSubscription{}, err
				}
				if err := record(ctx, c, "webhook.create"); err != nil {
					return CreatedSubscription{}, err
				}
				w := toAppSubscription(s)
				return CreatedSubscription{ID: w.ID, URL: w.URL, Events: w.Events, CreatedAt: w.CreatedAt, Secret: plain}, nil
			},
		},
		list: &action.Action[ListSubscriptions, SubscriptionPage]{
			Name: "list_webhook_subscriptions", Title: "List webhook subscriptions", Toolset: "admin", Admin: true,
			Class: action.Read, Risk: action.Risk{Stakes: action.Low, Reversible: true}, Scope: scope.Webhooks,
			Next: []string{"delete_webhook_subscription"},
			Description: "List the tenant's webhook subscriptions, newest first, without their secrets. Returns 20 per page; " +
				"send next_cursor as cursor to read on. Tenant admins only.",
			Run: func(ctx context.Context, c action.Caller, in ListSubscriptions) (SubscriptionPage, error) {
				pg, err := in.parse()
				if err != nil {
					return SubscriptionPage{}, err
				}
				ss, next, err := bus(c).Query(ctx, c.TenantID, pg)
				if err != nil {
					return SubscriptionPage{}, err
				}
				out := SubscriptionPage{Items: make([]Subscription, 0, len(ss)), HasMore: next != nil}
				for _, s := range ss {
					out.Items = append(out.Items, toAppSubscription(s))
				}
				if next != nil {
					out.NextCursor = next.Encode()
				}
				return out, nil
			},
		},
		delete: &action.Action[SubscriptionRef, Deleted]{
			Name: "delete_webhook_subscription", Title: "Delete a webhook subscription", Toolset: "admin", Admin: true,
			Class: action.Delete, Risk: action.Risk{Stakes: action.Low, Reversible: false}, Scope: scope.Webhooks,
			Summary: "Stops event delivery to the subscription's URL. The secret cannot be restored.",
			Next:    []string{"list_webhook_subscriptions"},
			Description: "Stop sending events to a subscription's URL and drop its queued deliveries. " +
				"Create a new subscription to resume. Tenant admins only.",
			Run: func(ctx context.Context, c action.Caller, in SubscriptionRef) (Deleted, error) {
				id, err := uuid.Parse(in.ID)
				if err != nil {
					return Deleted{}, errNotFound
				}
				err = bus(c).Delete(ctx, c.TenantID, id)
				switch {
				case errors.Is(err, webhookbus.ErrNotFound):
					return Deleted{}, errNotFound
				case err != nil:
					return Deleted{}, err
				}
				return Deleted(in), record(ctx, c, "webhook.delete")
			},
		},
	}
}

func record(ctx context.Context, c action.Caller, name string) error {
	return auditbus.New(auditdb.New(c.Q)).Record(ctx, auditbus.Event{
		TenantID: c.TenantID, UserID: c.UserID, Actor: c.Actor, Action: name, Outcome: "success", IP: c.IP, TraceID: otel.TraceID(ctx),
	})
}
