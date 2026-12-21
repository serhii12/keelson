// Package mux builds the whole HTTP handler. The middleware order and the
// route list live here and nowhere else.
package mux

import (
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/trace"

	"github.com/serhii12/keelson/app/domain/activityapp"
	"github.com/serhii12/keelson/app/domain/agentapp"
	"github.com/serhii12/keelson/app/domain/authapp"
	"github.com/serhii12/keelson/app/domain/checkapp"
	"github.com/serhii12/keelson/app/domain/docsapp"
	"github.com/serhii12/keelson/app/domain/hookapp"
	"github.com/serhii12/keelson/app/domain/mcpapp"
	"github.com/serhii12/keelson/app/domain/projectapp"
	"github.com/serhii12/keelson/app/domain/webhookapp"
	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/app/sdk/spa"
	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/domain/hookbus"
	"github.com/serhii12/keelson/business/domain/hookbus/stores/hookdb"
	"github.com/serhii12/keelson/business/domain/sessionbus"
	"github.com/serhii12/keelson/business/domain/userbus"
	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/business/types/feature"
	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/secret"
	"github.com/serhii12/keelson/foundation/web"
)

// Limits are the rate limits per key.
type Limits struct {
	IPPerSecond      float64
	IPBurst          int
	SignInPerSecond  float64
	SignInBurst      int
	AccountPerSecond float64
	AccountBurst     int
	ClientPerSecond  float64
	ClientBurst      int
	// ActiveAgentRuns caps a tenant's queued and running agent runs. Zero means no cap.
	ActiveAgentRuns int
}

// Registry returns every action. The HTTP routes, the agent runner, MCP and
// the CLI read it, so a capability is defined once. box seals webhook secrets.
func Registry(box *secret.Box) (*action.Registry, error) {
	defs := slices.Concat(projectapp.Actions(), agentapp.Actions(), activityapp.Actions(), webhookapp.Actions(box))
	return action.NewRegistry(defs...)
}

// Features returns the feature flags that are on for this deployment.
func Features(agents []string) []string {
	if len(agents) > 0 {
		return []string{feature.Agents}
	}
	return nil
}

// Keys derives the webhook secret box and the MCP request-state key from
// the app key, so one setting feeds both and neither can open the other.
func Keys(appKey []byte) (*secret.Box, []byte, error) {
	box, err := secret.NewBox(appKey, "webhook-secrets")
	if err != nil {
		return nil, nil, err
	}
	state, err := hkdf.Key(sha256.New, appKey, nil, "mcp-request-state", 32)
	if err != nil {
		return nil, nil, err
	}
	return box, state, nil
}

// Config is everything the handler needs.
type Config struct {
	Log           *slog.Logger
	Tracer        trace.Tracer
	Exporting     bool
	GitSHA        string
	Pool          *pgxpool.Pool
	State         *checkapp.State
	Auth          *auth.Authenticator
	Users         *userbus.Business
	Sessions      *sessionbus.Business
	Audit         *auditbus.Business
	Provider      *auth.Provider
	Issuer        string
	ClientID      string
	ClientSecret  secret.String
	PublicOrigin  string
	SessionMaxAge time.Duration
	CORSOrigins   []string
	// ClientIP picks the client address for rate limits and the audit trail.
	ClientIP     mid.IPSource
	MaxBodyBytes int64
	// RequestTimeout bounds each handler. Zero turns the deadline off.
	RequestTimeout time.Duration
	Limits         Limits
	WebhookSecret  secret.String
	// AppKey is at least 32 bytes. It seals webhook secrets and signs MCP state.
	AppKey []byte
	Agents []string
	// Dist is the built web app. Nil serves no web app, so every unknown
	// path gets the 404 problem.
	Dist fs.FS
	// OpenAPI is the contract that /openapi.json serves and /llms.txt names.
	OpenAPI []byte
}

// WebAPI returns the root handler and the App, whose Routes are the route
// inventory that tests walk.
func WebAPI(cfg Config) (http.Handler, *web.App, error) {
	ipLimiter := mid.NewLimiter(cfg.Limits.IPPerSecond, cfg.Limits.IPBurst)
	box, stateKey, err := Keys(cfg.AppKey)
	if err != nil {
		return nil, nil, err
	}
	actions, err := Registry(box)
	if err != nil {
		return nil, nil, err
	}
	features := Features(cfg.Agents)

	app := web.NewApp(
		func(ctx context.Context, msg string, args ...any) { cfg.Log.ErrorContext(ctx, msg, args...) },
		mid.Errors(cfg.Log),
		mid.Panics(),
		mid.Deadline(cfg.RequestTimeout),
		mid.Audit(mid.NewAuditor(cfg.Audit, cfg.Log), cfg.ClientIP),
		mid.RateLimit(ipLimiter, mid.ByIP(cfg.ClientIP)),
		mid.Features(features),
	)

	account := mid.NewLimiter(cfg.Limits.AccountPerSecond, cfg.Limits.AccountBurst)
	client := mid.NewLimiter(cfg.Limits.ClientPerSecond, cfg.Limits.ClientBurst)

	checkapp.Routes(app, cfg.Pool, cfg.State, cfg.GitSHA)

	authapp.Routes(app, authapp.Config{
		Log:           cfg.Log,
		Auth:          cfg.Auth,
		Users:         cfg.Users,
		Sessions:      cfg.Sessions,
		Audit:         cfg.Audit,
		Provider:      cfg.Provider,
		ClientID:      cfg.ClientID,
		ClientSecret:  cfg.ClientSecret,
		PublicOrigin:  cfg.PublicOrigin,
		SessionMaxAge: cfg.SessionMaxAge,
		ClientIP:      cfg.ClientIP,
		SignInLimiter: mid.NewLimiter(cfg.Limits.SignInPerSecond, cfg.Limits.SignInBurst),
		Account:       account,
	})

	projectapp.Routes(app, projectapp.Config{
		Auth:    cfg.Auth,
		Pool:    cfg.Pool,
		Account: account,
		Client:  client,
	})

	agentapp.Routes(app, agentapp.Config{
		Auth:    cfg.Auth,
		Pool:    cfg.Pool,
		Account: account,
		Client:  client,
		Agents:  cfg.Agents,
		Actions: actions,

		MaxActiveRuns: cfg.Limits.ActiveAgentRuns,
	})

	activityapp.Routes(app, activityapp.Config{
		Auth:    cfg.Auth,
		Pool:    cfg.Pool,
		Account: account,
		Client:  client,
	})

	webhookapp.Routes(app, webhookapp.Config{
		Auth:    cfg.Auth,
		Pool:    cfg.Pool,
		Box:     box,
		Account: account,
		Client:  client,
	})

	mcpapp.Routes(app, mcpapp.Config{
		Auth:         cfg.Auth,
		Pool:         cfg.Pool,
		Actions:      actions,
		Features:     features,
		PublicOrigin: cfg.PublicOrigin,
		Origins:      append([]string{cfg.PublicOrigin}, cfg.CORSOrigins...),
		Issuer:       cfg.Issuer,
		StateKey:     stateKey,
		Version:      cfg.GitSHA,
		Account:      account,
		Client:       client,
	})

	hookapp.Routes(app, hookbus.New(hookdb.New(cfg.Pool)), cfg.WebhookSecret)

	err = docsapp.Routes(app, docsapp.Config{
		Actions: actions, Features: features, OpenAPI: cfg.OpenAPI, PublicOrigin: cfg.PublicOrigin, MCPPath: mcpapp.Path,
	})
	if err != nil {
		return nil, nil, err
	}

	// Unknown API paths get a problem document, never the SPA's HTML. A
	// known path with the wrong method gets 405 and Allow.
	notFound := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		traceID := otel.TraceID(r.Context())
		if allow := app.Allowed(r); len(allow) > 0 {
			w.Header().Set("Allow", strings.Join(allow, ", "))
			web.WriteProblem(w, http.StatusMethodNotAllowed, "", traceID)
			return
		}
		web.WriteProblem(w, http.StatusNotFound, "", traceID)
	})
	// The raw handlers skip the app middleware, so they get the IP limit here.
	for _, prefix := range []string{"/api/", "/auth/", "/hooks/", "/debug/"} {
		app.HandleRaw(web.Route{Path: prefix, Access: "public"}, mid.RateLimitRaw(notFound, ipLimiter, cfg.ClientIP))
	}
	if cfg.Dist != nil {
		app.HandleRaw(web.Route{Path: "/", Access: "public"}, mid.RateLimitRaw(spa.Handler(cfg.Dist), ipLimiter, cfg.ClientIP))
	}

	var h http.Handler = app
	h, err = mid.CrossOrigin(h, cfg.CORSOrigins)
	if err != nil {
		return nil, nil, err
	}
	h = mid.MaxBody(h, cfg.MaxBodyBytes)
	h = mid.CORS(h, cfg.CORSOrigins)
	h = mid.SecureHeaders(h, strings.HasPrefix(cfg.PublicOrigin, "https://"))
	h = mid.DescribedBy(h, docsapp.LLMsPath)
	h = mid.Observe(h, mid.ObserveConfig{
		Log: cfg.Log, Tracer: cfg.Tracer, Exporting: cfg.Exporting, Version: cfg.GitSHA, Health: checkapp.HealthPaths,
	})

	return h, app, nil
}
