package authapp

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/domain/sessionbus"
	"github.com/serhii12/keelson/business/domain/userbus"
	"github.com/serhii12/keelson/foundation/secret"
	"github.com/serhii12/keelson/foundation/web"
)

// Config holds what the routes need.
type Config struct {
	Log           *slog.Logger
	Auth          *auth.Authenticator
	Users         *userbus.Business
	Sessions      *sessionbus.Business
	Audit         *auditbus.Business
	Provider      *auth.Provider
	ClientID      string
	ClientSecret  secret.String
	PublicOrigin  string
	SessionMaxAge time.Duration
	ClientIP      mid.IPSource
	SignInLimiter *mid.Limiter
	Account       *mid.Limiter
}

// Routes registers the sign-in routes. While the provider is unreachable,
// sign-in answers 503 and the other routes keep working.
func Routes(app *web.App, cfg Config) {
	a := &api{
		log:           cfg.Log,
		provider:      cfg.Provider,
		clientID:      cfg.ClientID,
		clientSecret:  cfg.ClientSecret,
		redirectURL:   strings.TrimRight(cfg.PublicOrigin, "/") + "/auth/callback",
		users:         cfg.Users,
		sessions:      cfg.Sessions,
		audit:         cfg.Audit,
		sessionMaxAge: cfg.SessionMaxAge,
		clientIP:      cfg.ClientIP,
	}

	signIn := mid.RateLimit(cfg.SignInLimiter, mid.ByIP(cfg.ClientIP))
	public := auth.Public.Label()

	app.Handle(web.Route{Method: http.MethodGet, Path: "/auth/login", Access: public}, a.login, signIn)
	app.Handle(web.Route{Method: http.MethodGet, Path: "/auth/callback", Access: public}, a.callback, signIn)

	sessionOnly := auth.Session
	app.Handle(web.Route{Method: http.MethodPost, Path: "/auth/logout", Access: sessionOnly.Label()}, a.logout,
		mid.Authenticate(cfg.Auth, sessionOnly))

	sessionOrBearer := auth.Session | auth.Bearer
	app.Handle(web.Route{Method: http.MethodGet, Path: "/api/v1/me", Access: sessionOrBearer.Label()}, a.me,
		mid.Authenticate(cfg.Auth, sessionOrBearer), mid.RateLimit(cfg.Account, mid.ByAccount()))
	app.Handle(web.Route{Method: http.MethodPut, Path: "/api/v1/me/tenant", Access: sessionOnly.Label()}, a.switchTenant,
		mid.Authenticate(cfg.Auth, sessionOnly), mid.RateLimit(cfg.Account, mid.ByAccount()))
}
