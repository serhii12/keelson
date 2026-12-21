// Package webhookapp is the HTTP door and the action definitions for
// outbound webhook subscriptions.
package webhookapp

import (
	"net/http"
	"strconv"

	"github.com/serhii12/keelson/app/sdk/actionhttp"
	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/errs"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/foundation/secret"
	"github.com/serhii12/keelson/foundation/web"
)

// Config holds what the routes need.
type Config struct {
	Auth    *auth.Authenticator
	Pool    *sqldb.Pool
	Box     *secret.Box
	Account *mid.Limiter
	Client  *mid.Limiter
}

// Routes registers the subscription routes. Each runs one registry action.
// Create has no Idempotency-Key replay, because the stored response would
// hold the plain secret.
func Routes(app *web.App, cfg Config) {
	a := newActions(cfg.Box)
	access := auth.Session | auth.Bearer
	chain := func(scope string) []web.MidFunc {
		return []web.MidFunc{
			mid.Authenticate(cfg.Auth, access),
			mid.Authorize(scope),
			mid.RateLimit(cfg.Account, mid.ByAccount()),
			mid.RateLimit(cfg.Client, mid.ByClient()),
			mid.Transaction(cfg.Pool),
		}
	}

	app.Handle(actionhttp.Route(http.MethodPost, "/api/v1/webhook-subscriptions", access, a.create),
		actionhttp.Handler(a.create, bindCreate, respondCreated), chain(a.create.Scope)...)
	app.Handle(actionhttp.Route(http.MethodGet, "/api/v1/webhook-subscriptions", access, a.list),
		actionhttp.Handler(a.list, bindList, respondPage), chain(a.list.Scope)...)
	app.Handle(actionhttp.Route(http.MethodDelete, "/api/v1/webhook-subscriptions/{id}", access, a.delete),
		actionhttp.Handler(a.delete, bindRef, respondDeleted), chain(a.delete.Scope)...)
}

func bindCreate(r *http.Request) (NewSubscription, error) {
	var ns NewSubscription
	err := web.Decode(r, &ns)
	return ns, err
}

func bindList(r *http.Request) (ListSubscriptions, error) {
	qs, fe, err := web.Query(r, "limit", "cursor")
	if err != nil {
		return ListSubscriptions{}, errs.Errorf(errs.InvalidArgument, "The query string is malformed.")
	}
	in := ListSubscriptions{Cursor: qs.Get("cursor")}
	if v := qs.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			fe.Add("limit", "must be a number from 1 to 100")
		}
		in.Limit = max(n, 0)
	}
	return in, fe.Err()
}

func bindRef(r *http.Request) (SubscriptionRef, error) {
	return SubscriptionRef{ID: web.Param(r, "id")}, nil
}

func respondCreated(s CreatedSubscription) web.Encoder {
	return web.JSON{Status: http.StatusCreated, Value: s, Header: http.Header{"Location": {"/api/v1/webhook-subscriptions/" + s.ID}}}
}

func respondPage(p SubscriptionPage) web.Encoder { return p }

func respondDeleted(Deleted) web.Encoder { return nil }
