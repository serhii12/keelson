package agentapp

import (
	"net/http"

	"github.com/serhii12/keelson/app/sdk/actionhttp"
	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/foundation/web"
)

// Config holds what the routes need. Agents lists the agent names that runs
// can start. Empty means no model is configured. Actions gives each pending
// approval its title, risk and summary.
type Config struct {
	Auth    *auth.Authenticator
	Pool    *sqldb.Pool
	Account *mid.Limiter
	Client  *mid.Limiter
	Agents  []string
	Actions *action.Registry
	// MaxActiveRuns caps a tenant's queued and running runs. Zero means no cap.
	MaxActiveRuns int
}

// Routes registers the agent run routes.
func Routes(app *web.App, cfg Config) {
	access := auth.Session | auth.Bearer
	a := &api{auth: cfg.Auth, access: access, agents: cfg.Agents, actions: cfg.Actions, pool: cfg.Pool, maxActive: cfg.MaxActiveRuns}
	rate := rateAction()
	mem := newMemoryActions()
	scope := auth.ScopeAgentsRun

	limits := []web.MidFunc{
		mid.Authenticate(cfg.Auth, access),
		mid.Authorize(scope),
		mid.RateLimit(cfg.Account, mid.ByAccount()),
		mid.RateLimit(cfg.Client, mid.ByClient()),
	}
	chain := func(extra ...web.MidFunc) []web.MidFunc {
		return append(append(append([]web.MidFunc{}, limits...), mid.Transaction(cfg.Pool)), extra...)
	}
	route := func(method, path string) web.Route {
		return web.Route{Method: method, Path: path, Access: access.Label(), Scope: scope}
	}

	app.Handle(route(http.MethodPost, "/api/v1/agent-runs"), a.create, chain(mid.Idempotency())...)
	app.Handle(route(http.MethodGet, "/api/v1/agent-runs"), a.query, chain()...)
	app.Handle(route(http.MethodGet, "/api/v1/agent-runs/{id}"), a.queryByID, chain()...)
	app.Handle(route(http.MethodPost, "/api/v1/agent-runs/{id}/approvals"), a.decide, chain()...)
	app.Handle(route(http.MethodPost, "/api/v1/agent-runs/{id}/cancel"), a.cancel, chain()...)
	app.Handle(actionhttp.Route(http.MethodPost, "/api/v1/agent-runs/{id}/feedback", access, rate),
		actionhttp.Handler(rate, bindRate, respondFeedback), chain()...)
	app.Handle(actionhttp.Route(http.MethodGet, "/api/v1/agent-memory", access, mem.list),
		actionhttp.Handler(mem.list, bindListMemory, respondMemoryPage), chain()...)
	app.Handle(actionhttp.Route(http.MethodPut, "/api/v1/agent-memory/{name}", access, mem.set),
		actionhttp.Handler(mem.set, bindSetMemory, respondNote), chain()...)
	app.Handle(actionhttp.Route(http.MethodDelete, "/api/v1/agent-memory/{name}", access, mem.delete),
		actionhttp.Handler(mem.delete, bindMemoryRef, respondMemoryDeleted), chain()...)

	// The stream opens a short transaction per poll, so one open stream never
	// holds a database connection.
	app.Handle(route(http.MethodGet, "/api/v1/agent-runs/{id}/events"), a.events, limits...)
}
