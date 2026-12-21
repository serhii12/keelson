// Package hookapp receives signed webhooks from other services. Copy it for
// a real provider and change the source name and the event handling.
package hookapp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/serhii12/keelson/app/sdk/errs"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/business/domain/hookbus"
	"github.com/serhii12/keelson/foundation/secret"
	"github.com/serhii12/keelson/foundation/web"
	"github.com/serhii12/keelson/foundation/webhook"
)

const (
	source    = "demo"
	tolerance = 5 * time.Minute
)

type api struct {
	hooks  *hookbus.Business
	secret secret.String
}

type event struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

func (a *api) receive(ctx context.Context, r *http.Request) web.Encoder {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return errs.ReadBody(err)
	}

	// Verify the raw bytes before parsing, because a parser that normalizes
	// input would let a changed body pass with the old signature.
	sig := r.Header.Get("Webhook-Signature")
	err = webhook.Verify([]byte(a.secret.Reveal()), sig, body, time.Now(), tolerance)
	if err != nil {
		result(ctx, "rejected", attribute.String("app.webhook.reject_reason", rejectReason(err)))
		return errs.Errorf(errs.InvalidArgument, "Invalid signature.")
	}

	var ev event
	err = json.Unmarshal(body, &ev)
	if err != nil || ev.ID == "" {
		return errs.Errorf(errs.InvalidArgument, "The event must be JSON with an id.")
	}

	// Providers retry until they see a 2xx, so the same event can arrive twice.
	fresh, err := a.hooks.Accept(ctx, source, ev.ID)
	if err != nil {
		return errs.Wrap(errs.Internal, err, "")
	}
	if !fresh {
		result(ctx, "duplicate")
		return web.JSON{Value: map[string]string{"status": "duplicate"}}
	}

	result(ctx, "accepted", attribute.String("app.webhook.event_type", ev.Type))
	return web.JSON{Value: map[string]string{"status": "accepted"}}
}

func result(ctx context.Context, outcome string, extra ...attribute.KeyValue) {
	mid.AddEvent(ctx, append([]attribute.KeyValue{
		attribute.String("app.event", "webhook."+source),
		attribute.String("app.webhook.result", outcome),
	}, extra...)...)
}

func rejectReason(err error) string {
	switch {
	case errors.Is(err, webhook.ErrStale):
		return "stale"
	case errors.Is(err, webhook.ErrSignature):
		return "signature"
	}
	return "malformed"
}

// Routes registers the webhook route when a secret is configured.
func Routes(app *web.App, hooks *hookbus.Business, s secret.String) {
	if s.IsZero() {
		return
	}
	a := &api{hooks: hooks, secret: s}
	app.Handle(web.Route{Method: http.MethodPost, Path: "/hooks/demo", Access: "public+hmac"}, a.receive)
}
