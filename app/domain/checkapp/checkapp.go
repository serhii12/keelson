// Package checkapp serves the health and version endpoints. They skip all
// middleware, so a broken middleware dependency cannot make a healthy process look dead.
package checkapp

import (
	"context"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/web"
)

// State is the readiness of the process.
type State struct {
	migrated atomic.Bool
	draining atomic.Bool
}

// SetMigrated marks migrations as applied.
func (s *State) SetMigrated() { s.migrated.Store(true) }

// SetDraining makes /up fail so new traffic stops before shutdown.
func (s *State) SetDraining() { s.draining.Store(true) }

// pingBudget is how long /up waits for the database. kamal-proxy gives up
// on /up after 5 s, so a slow but live database still answers in time.
const pingBudget = 2 * time.Second

// HealthPaths are the paths a proxy polls. Their spans are not exported.
var HealthPaths = []string{"/up", "/livez"}

// Routes registers /up, /livez and /version.json.
func Routes(app *web.App, pool *sqldb.Pool, state *State, gitSHA string) {
	public := "public"

	// A 503 is the generic problem body with the trace ID. Why it failed
	// goes to the wide event only, so /up reveals nothing about the topology.
	app.HandleRaw(web.Route{Method: http.MethodGet, Path: "/up", Access: public}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		unavailable := func(why string) {
			otel.AddEvent(ctx, attribute.String("app.health.state", why))
			web.WriteProblem(w, http.StatusServiceUnavailable, "", otel.TraceID(ctx))
		}
		switch {
		case state.draining.Load():
			unavailable("draining")
			return
		case !state.migrated.Load():
			unavailable("migrating")
			return
		}

		pingCtx, cancel := context.WithTimeout(ctx, pingBudget)
		defer cancel()
		if err := pool.Ping(pingCtx); err != nil {
			unavailable("database_unavailable")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("ok"))
	}))

	// /livez checks nothing external, so a database outage cannot cause a restart loop.
	app.HandleRaw(web.Route{Method: http.MethodGet, Path: "/livez", Access: public}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))

	app.HandleRaw(web.Route{Method: http.MethodGet, Path: "/version.json", Access: public}, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(`{"sha":` + strconv.Quote(gitSHA) + `}`))
	}))
}
