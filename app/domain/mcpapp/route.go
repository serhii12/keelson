// Package mcpapp is the remote MCP server at POST /mcp. It speaks the
// stateless 2026-07-28 Streamable HTTP transport with JSON responses and
// answers legacy 2025-11-25 clients too. Every tool is a registry action,
// so MCP cannot drift from the HTTP routes or the agent tools.
package mcpapp

import (
	"net/http"

	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/web"
)

// Config holds what the MCP door needs.
type Config struct {
	Auth    *auth.Authenticator
	Pool    *sqldb.Pool
	Actions *action.Registry
	// Features are the flags that are on. Tools of other flags are hidden.
	Features []string
	// PublicOrigin makes the resource URL, PublicOrigin + "/mcp", which
	// bearer tokens must name as their audience.
	PublicOrigin string
	// Origins are the browser origins allowed to call /mcp.
	Origins []string
	// Issuer is the authorization server named in the resource metadata.
	Issuer string
	// StateKey signs the request state of a confirmation round trip.
	StateKey []byte
	Version  string
	Account  *mid.Limiter
	Client   *mid.Limiter
}

// Path is the MCP endpoint.
const Path = "/mcp"

// Routes registers POST /mcp and the protected resource metadata. Other
// methods on /mcp get 405 from the router, as the transport requires.
func Routes(app *web.App, cfg Config) {
	s := newServer(cfg)
	app.Handle(web.Route{Method: http.MethodPost, Path: Path, Access: auth.Bearer.Label()}, s.handle,
		s.checkOrigin,
		s.authenticate,
		mid.RateLimit(cfg.Account, mid.ByAccount()),
		mid.RateLimit(cfg.Client, mid.ByClient()),
	)
	// Without this, GET /mcp would fall through to the web app shell.
	app.HandleRaw(web.Route{Path: Path, Access: "public"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", http.MethodPost)
		web.WriteProblem(w, http.StatusMethodNotAllowed, "The MCP endpoint takes POST only.", otel.TraceID(r.Context()))
	}))
	public := web.Route{Method: http.MethodGet, Path: "/.well-known/oauth-protected-resource", Access: "public"}
	app.Handle(public, s.metadata)
	public.Path += Path
	app.Handle(public, s.metadata)
}
