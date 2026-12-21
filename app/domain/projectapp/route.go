package projectapp

import (
	"net/http"

	"github.com/serhii12/keelson/app/sdk/actionhttp"
	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/foundation/web"
)

// Config holds what the routes need.
type Config struct {
	Auth    *auth.Authenticator
	Pool    *sqldb.Pool
	Account *mid.Limiter
	Client  *mid.Limiter
}

// Routes registers the project routes. Each runs one registry action.
func Routes(app *web.App, cfg Config) {
	a := newActions()
	access := auth.Session | auth.Bearer

	chain := func(scope string, extra ...web.MidFunc) []web.MidFunc {
		return append([]web.MidFunc{
			mid.Authenticate(cfg.Auth, access),
			mid.Authorize(scope),
			mid.RateLimit(cfg.Account, mid.ByAccount()),
			mid.RateLimit(cfg.Client, mid.ByClient()),
			mid.Transaction(cfg.Pool),
		}, extra...)
	}

	app.Handle(actionhttp.Route(http.MethodGet, "/api/v1/projects", access, a.list),
		actionhttp.Handler(a.list, bindList, respondPage), chain(a.list.Scope)...)
	app.Handle(actionhttp.Route(http.MethodPost, "/api/v1/projects", access, a.create),
		actionhttp.Handler(a.create, bindCreate, respondCreated), chain(a.create.Scope, mid.Idempotency())...)
	app.Handle(actionhttp.Route(http.MethodGet, "/api/v1/projects/{id}", access, a.get),
		actionhttp.Handler(a.get, bindRef, respondProject), chain(a.get.Scope)...)
	app.Handle(actionhttp.Route(http.MethodPatch, "/api/v1/projects/{id}", access, a.update),
		actionhttp.Handler(a.update, bindUpdate, respondProject), chain(a.update.Scope)...)
	app.Handle(actionhttp.Route(http.MethodDelete, "/api/v1/projects/{id}", access, a.delete),
		actionhttp.Handler(a.delete, bindRef, respondDeleted), chain(a.delete.Scope)...)
}
