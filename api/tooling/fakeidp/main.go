// Command fakeidp runs the development OpenID Connect provider for local
// sign-in and end-to-end tests. It refuses to start when APP_ENV=production.
// It reads .env as the app does, so one OIDC_ISSUER and one PORT or
// PUBLIC_ORIGIN set both sides.
//
//	FAKEIDP_ISSUER    issuer URL, default OIDC_ISSUER, then http://127.0.0.1:9999
//	FAKEIDP_ADDR      listen address, default the host and port of the issuer
//	FAKEIDP_REDIRECTS comma-separated redirect URIs, default PUBLIC_ORIGIN
//	                  (or http://localhost:PORT) + /auth/callback, and the e2e one
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/serhii12/keelson/foundation/config"
	"github.com/serhii12/keelson/foundation/fakeidp"
	"github.com/serhii12/keelson/foundation/logger"
)

func main() {
	log := logger.New(os.Stdout, slog.LevelInfo, "fakeidp", nil)
	if err := run(log); err != nil {
		log.Error("fakeidp", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	lookup, err := config.WithDotEnv(".env", os.LookupEnv)
	if err != nil {
		return err
	}
	env := func(key, def string) string {
		if v, _ := lookup(key); v != "" {
			return v
		}
		return def
	}
	if env("APP_ENV", "") == "production" {
		return errors.New("refusing to run a fake identity provider with APP_ENV=production")
	}

	issuer := strings.TrimRight(env("FAKEIDP_ISSUER", env("OIDC_ISSUER", "http://127.0.0.1:9999")), "/")
	iu, err := url.Parse(issuer)
	if err != nil || iu.Host == "" {
		return errors.New("FAKEIDP_ISSUER or OIDC_ISSUER must be an http URL with a host and port")
	}
	addr := env("FAKEIDP_ADDR", iu.Host)
	origin := strings.TrimRight(env("PUBLIC_ORIGIN", "http://localhost:"+env("PORT", "3000")), "/")
	redirects := strings.Split(env("FAKEIDP_REDIRECTS", origin+"/auth/callback,http://127.0.0.1:4173/auth/callback"), ",")

	idp, err := fakeidp.New(fakeidp.Config{
		Issuer:       issuer,
		ClientID:     "keelson",
		ClientSecret: "dev-secret",
		RedirectURIs: redirects,
		APIAudience:  "keelson-api",
		Users: []fakeidp.User{
			{Subject: "alice", Email: "alice@example.com", Name: "Alice"},
			{Subject: "bob", Email: "bob@example.com", Name: "Bob"},
			{Subject: "carol", Email: "carol@example.com", Name: "Carol"},
		},
	})
	if err != nil {
		return err
	}

	srv := &http.Server{Addr: addr, Handler: idp, ReadHeaderTimeout: 5 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("listening", "addr", addr, "issuer", issuer, "redirects", redirects)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
