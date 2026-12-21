// Package web is a small layer over net/http.ServeMux. Handlers return a
// value, and every route carries an access label so tests can walk the routes.
package web

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/serhii12/keelson/foundation/otel"
)

// Encoder is a response body that can encode itself.
type Encoder interface {
	Encode() (data []byte, contentType string, err error)
}

// HandlerFunc handles a request and returns the response value. An error
// response is an Encoder that also implements error.
type HandlerFunc func(ctx context.Context, r *http.Request) Encoder

// MidFunc wraps a HandlerFunc. The first MidFunc in a list runs first.
type MidFunc func(next HandlerFunc) HandlerFunc

// Route describes one registered route and its access label, such as
// "public". Action names the registry action the route runs, if any.
type Route struct {
	Method string
	Path   string
	Access string
	Scope  string
	Action string
}

// Pattern returns the ServeMux pattern for the route.
func (r Route) Pattern() string {
	if r.Method == "" {
		return r.Path
	}
	return r.Method + " " + r.Path
}

// App is the application router.
type App struct {
	mux    *http.ServeMux
	mw     []MidFunc
	routes []Route
	log    func(ctx context.Context, msg string, args ...any)
}

// NewApp returns an App. mw runs around every handler registered with Handle.
func NewApp(log func(ctx context.Context, msg string, args ...any), mw ...MidFunc) *App {
	return &App{mux: http.NewServeMux(), mw: mw, log: log}
}

// Handle registers h for rt with the app middleware outside the route
// middleware.
func (a *App) Handle(rt Route, h HandlerFunc, mw ...MidFunc) {
	h = wrap(mw, h)
	h = wrap(a.mw, h)

	a.mux.HandleFunc(rt.Pattern(), func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if err := Respond(ctx, w, h(ctx, r)); err != nil {
			a.log(ctx, "web: respond failed", "err", err)
		}
	})
	a.routes = append(a.routes, rt)
}

// HandleRaw registers a plain http.Handler with no app middleware. Use it
// only for health checks and static files.
func (a *App) HandleRaw(rt Route, h http.Handler) {
	a.mux.Handle(rt.Pattern(), h)
	a.routes = append(a.routes, rt)
}

// Allowed returns the methods that a route with a method accepts for the
// path of r. A catch-all registered without a method would answer 404 for a
// known path called with the wrong method. With this it can answer 405.
func (a *App) Allowed(r *http.Request) []string {
	var out []string
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		probe := r.Clone(r.Context())
		probe.Method = m
		if _, pattern := a.mux.Handler(probe); strings.HasPrefix(pattern, m+" ") {
			out = append(out, m)
			if m == http.MethodGet {
				out = append(out, http.MethodHead)
			}
		}
	}
	return out
}

// Routes returns a copy of every registered route.
func (a *App) Routes() []Route { return slices.Clone(a.routes) }

// ServeHTTP implements http.Handler. Unmatched requests get a problem
// document instead of the ServeMux plain text.
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h, pattern := a.mux.Handler(r)
	if pattern != "" {
		a.mux.ServeHTTP(w, r) // sets r.Pattern and the path values; Handler does not
		return
	}

	rec := &headerRecorder{header: http.Header{}}
	h.ServeHTTP(rec, r)

	traceID := otel.TraceID(r.Context())
	switch {
	case rec.status >= 300 && rec.status < 400:
		maps.Copy(w.Header(), rec.header)
		w.WriteHeader(rec.status)
	case rec.status == http.StatusMethodNotAllowed:
		w.Header().Set("Allow", rec.header.Get("Allow"))
		WriteProblem(w, http.StatusMethodNotAllowed, "", traceID)
	default:
		WriteProblem(w, http.StatusNotFound, "", traceID)
	}
}

func wrap(mw []MidFunc, h HandlerFunc) HandlerFunc {
	for _, m := range slices.Backward(mw) {
		if m != nil {
			h = m(h)
		}
	}
	return h
}

// headerRecorder keeps the status and headers of the ServeMux fallback
// handlers and drops their plain-text body.
type headerRecorder struct {
	header http.Header
	status int
}

func (h *headerRecorder) Header() http.Header         { return h.header }
func (h *headerRecorder) Write(b []byte) (int, error) { return len(b), nil }
func (h *headerRecorder) WriteHeader(status int)      { h.status = status }
