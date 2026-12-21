// Command app is the service: API, sign-in, background jobs and the
// embedded web app, in one binary. Its subcommands are the operator CLI;
// run app help to list them.
package main

import (
	"context"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/serhii12/keelson/api"
	"github.com/serhii12/keelson/app/domain/checkapp"
	"github.com/serhii12/keelson/app/domain/projectapp"
	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/debug"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/app/sdk/mux"
	"github.com/serhii12/keelson/business/domain/agentbus"
	"github.com/serhii12/keelson/business/domain/agentbus/agents"
	"github.com/serhii12/keelson/business/domain/agentbus/runner"
	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/domain/auditbus/stores/auditdb"
	"github.com/serhii12/keelson/business/domain/sessionbus"
	"github.com/serhii12/keelson/business/domain/sessionbus/stores/sessiondb"
	"github.com/serhii12/keelson/business/domain/userbus"
	"github.com/serhii12/keelson/business/domain/userbus/stores/userdb"
	"github.com/serhii12/keelson/business/domain/webhookbus"
	"github.com/serhii12/keelson/business/domain/webhookbus/deliverer"
	"github.com/serhii12/keelson/business/sdk/agent"
	"github.com/serhii12/keelson/business/sdk/idem"
	"github.com/serhii12/keelson/business/sdk/jobs"
	"github.com/serhii12/keelson/business/sdk/migrate"
	"github.com/serhii12/keelson/business/sdk/nonce"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/foundation/config"
	"github.com/serhii12/keelson/foundation/llm/anthropic"
	"github.com/serhii12/keelson/foundation/llm/openaicompat"
	"github.com/serhii12/keelson/foundation/logger"
	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/safehttp"
	"github.com/serhii12/keelson/foundation/webhook"
)

// gitSHA is set at build time with -ldflags "-X main.gitSHA=<sha>".
var gitSHA = ""

func main() {
	os.Exit(cli(context.Background(), os.Args[1:], os.Stdout, os.Stderr, devLookup()))
}

// devLookup adds the .env file of the working directory outside production,
// so bin/app reads the same settings as make. A production server takes
// its settings from the environment only.
func devLookup() func(string) (string, bool) {
	lookup := config.Lookup()
	if v, _ := lookup("APP_ENV"); v == "production" {
		return lookup
	}
	withFile, err := config.WithDotEnv(".env", lookup)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "warning: .env is ignored:", err)
		return lookup
	}
	return withFile
}

func serveFlags(*flag.FlagSet) func(env) error {
	return func(e env) error {
		if err := noArgs(e); err != nil {
			return err
		}
		cfg, err := loadConfig(e.lookup)
		if err != nil {
			return err
		}
		if err := cfg.Validate(); err != nil {
			return &cliError{Code: "invalid_argument", Message: err.Error(), Hint: "Fix the settings named above. Run app doctor for every check.", exit: exitFailure}
		}
		log := logger.New(e.stdout, slog.LevelInfo, "app", otel.TraceID)
		if err := serve(e.ctx, log, cfg); err != nil {
			log.Error("startup", "err", err)
			return &cliError{Code: "internal", Message: "The server stopped: " + err.Error(), Hint: "Run app doctor to find the cause.", exit: exitFailure}
		}
		return nil
	}
}

// loadConfig reads the settings. It does not validate them, so doctor can
// report every problem as a check.
func loadConfig(lookup func(string) (string, bool)) (Config, error) {
	var cfg Config
	if err := config.Parse(nil, &cfg, lookup); err != nil {
		return cfg, &cliError{Code: "invalid_argument", Message: err.Error(), Hint: "Fix the settings named above. Run app help serve to list them.", exit: exitFailure}
	}
	if gitSHA != "" {
		cfg.GitSHA = gitSHA
	}
	cfg.fillDevDefaults()
	return cfg, nil
}

func serve(ctx context.Context, log *slog.Logger, cfg Config) error {
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	log.InfoContext(ctx, "starting", "env", cfg.Env, "sha", cfg.GitSHA, "config", fmt.Sprintf("%+v", cfg))

	tp, err := otel.Init(ctx, otel.Config{
		ServiceName: cfg.Otel.ServiceName,
		Version:     cfg.GitSHA,
		Environment: cfg.Env,
		Endpoint:    cfg.Otel.Endpoint,
		SampleRatio: cfg.Otel.SampleRatio,
	})
	if err != nil {
		return err
	}
	defer func() {
		flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if shutdownErr := tp.Shutdown(flushCtx); shutdownErr != nil {
			log.Error("telemetry shutdown", "err", shutdownErr)
		}
	}()

	pool, err := sqldb.Open(ctx, sqldb.Config{URL: cfg.DB.URL.Reveal(), MaxConns: cfg.DB.MaxConns})
	if err != nil {
		return err
	}
	defer pool.Close()

	users := userbus.New(userdb.New(pool))
	sessions := sessionbus.New(sessiondb.New(pool), sessionbus.Config{
		Idle: cfg.Session.Idle, Absolute: cfg.Session.Absolute, LoginTTL: 10 * time.Minute,
	})
	audit := auditbus.New(auditdb.New(pool))

	provider := auth.NewProvider(log, cfg.OIDC.Issuer)
	authn := auth.New(log, users, sessions, auth.Config{Provider: provider, APIAudience: cfg.OIDC.APIAudience, MaxTokenLifetime: cfg.OIDC.MaxLifetime})

	appKey, err := hex.DecodeString(cfg.AppKey.Reveal())
	if err != nil {
		return fmt.Errorf("APP_KEY: %w", err)
	}
	trusted, err := cfg.trustedProxies()
	if err != nil {
		return err
	}
	box, _, err := mux.Keys(appKey)
	if err != nil {
		return err
	}
	actions, err := mux.Registry(box)
	if err != nil {
		return err
	}
	all := agents.All()

	model := newModel(cfg)
	var running []string
	if model != nil {
		running = agentNames()
	}

	state := &checkapp.State{}
	handler, _, err := mux.WebAPI(mux.Config{
		Log:            log,
		Tracer:         tp.Tracer,
		Exporting:      tp.Exporting,
		GitSHA:         cfg.GitSHA,
		Pool:           pool,
		State:          state,
		Auth:           authn,
		Users:          users,
		Sessions:       sessions,
		Audit:          audit,
		Provider:       provider,
		Issuer:         cfg.OIDC.Issuer,
		ClientID:       cfg.OIDC.ClientID,
		ClientSecret:   cfg.OIDC.ClientSecret,
		PublicOrigin:   cfg.Web.PublicOrigin,
		SessionMaxAge:  cfg.Session.Absolute,
		CORSOrigins:    cfg.Web.CORSOrigins,
		ClientIP:       mid.IPSource{Header: cfg.Web.ClientIPHeader, Trusted: trusted},
		MaxBodyBytes:   cfg.Web.MaxBodyBytes,
		RequestTimeout: cfg.Web.RequestTimeout,
		Limits:         cfg.Limits,
		WebhookSecret:  cfg.WebhookSecret,
		AppKey:         appKey,
		Agents:         running,
		Dist:           webDist,
		OpenAPI:        api.OpenAPI,
	})
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              net.JoinHostPort(cfg.Web.Host, strconv.Itoa(cfg.Web.Port)),
		Handler:           handler,
		ReadHeaderTimeout: cfg.Web.ReadHeaderTimeout,
		ReadTimeout:       cfg.Web.ReadTimeout,
		WriteTimeout:      cfg.Web.WriteTimeout,
		IdleTimeout:       cfg.Web.IdleTimeout,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
		BaseContext:       func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}

	debugSrv := &http.Server{
		Addr:              cfg.Web.DebugAddr,
		Handler:           debug.Mux(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      60 * time.Second, // a 30 s CPU profile must fit
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	serverErrors := make(chan error, 2)
	var wg sync.WaitGroup

	// Listen before migrating, so /up answers "migrating" instead of
	// refusing connections while a long migration runs.
	wg.Go(func() {
		log.InfoContext(ctx, "api listening", "addr", srv.Addr)
		if serveErr := srv.ListenAndServe(); !errors.Is(serveErr, http.ErrServerClosed) {
			serverErrors <- serveErr
		}
	})
	wg.Go(func() {
		if serveErr := debugSrv.ListenAndServe(); !errors.Is(serveErr, http.ErrServerClosed) {
			serverErrors <- serveErr
		}
	})

	wg.Go(func() {
		if _, discErr := provider.Get(ctx); discErr != nil {
			log.WarnContext(ctx, "sign-in is unavailable until oidc discovery succeeds", "err", discErr)
		}
	})

	// Production migrates before the deploy starts this process, so the
	// server holds only the runtime role and checks the schema.
	if cfg.Env != "production" {
		n, err := migrateAsOwner(ctx, cfg.migrateURL())
		if err != nil {
			return err
		}
		log.InfoContext(ctx, "migrations applied", "count", n)
	}
	if err := migrate.Check(ctx, pool); err != nil {
		return err
	}
	state.SetMigrated()

	workCtx, stopWork := context.WithCancel(context.WithoutCancel(ctx))
	queue := jobs.New(pool, log, tp.Exporting)
	queue.Handle(projectapp.CreatedJob, projectCreated)
	queue.Handle(webhookbus.DeliverJob, deliverer.New(pool, box, webhook.Sender{Client: safehttp.NewClient(10 * time.Second)}).Handle)
	if model != nil {
		turns := runner.New(runner.Config{
			Pool:     pool,
			Model:    model,
			Agents:   all,
			Actions:  actions,
			Features: mux.Features(running),
			Price:    runner.Price{Input: cfg.LLM.PriceInput, Output: cfg.LLM.PriceOutput, CacheRead: cfg.LLM.PriceCacheRead},
			Caps: agent.Caps{
				MaxTurns:            cfg.Agent.MaxTurns,
				MaxToolCallsPerTurn: cfg.Agent.MaxToolCalls,
				MaxOutputTokens:     cfg.Agent.MaxOutputTokens,
				ToolTimeout:         cfg.Agent.ToolTimeout,
				ContextBudget:       cfg.Agent.ContextTokens,
				KeepTurns:           cfg.Agent.KeepTurns,
			},
		})
		queue.Handle(agentbus.TurnJob, turns.Handle)
	}
	queue.Handle("sessions.sweep", func(ctx context.Context, _ jobs.Job) error {
		_, err := sessions.Sweep(ctx)
		return err
	})
	queue.Handle("expired.sweep", func(ctx context.Context, _ jobs.Job) error {
		_, ierr := idem.Sweep(ctx, pool)
		_, nerr := nonce.Sweep(ctx, pool)
		return errors.Join(ierr, nerr)
	})
	wg.Go(func() { queue.Run(workCtx) })
	wg.Go(func() { queue.Watch(workCtx) })
	wg.Go(func() { schedule(workCtx, log, pool) })

	select {
	case err := <-serverErrors:
		stopWork()
		return fmt.Errorf("server: %w", err)
	case <-ctx.Done():
	}

	// Fail readiness first and wait, so the proxy stops sending new requests
	// before the listener closes. The wait plus the drain must stay under the
	// container stop timeout, or the process is killed mid-request.
	log.Info("shutdown started")
	state.SetDraining()
	time.Sleep(cfg.Shutdown.DrainDelay)

	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.Shutdown.Timeout)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		log.Error("shutdown", "err", err)
		if err := srv.Close(); err != nil {
			log.Error("close", "err", err)
		}
	}
	if err := debugSrv.Shutdown(sctx); err != nil {
		log.Error("debug shutdown", "err", err)
	}
	stopWork()
	wg.Wait()

	log.Info("shutdown complete")
	return nil
}

func agentNames() []string { return slices.Sorted(maps.Keys(agents.All())) }

// migrateAsOwner migrates on its own short-lived pool, so the owner
// credential never serves a request.
func migrateAsOwner(ctx context.Context, url string) (int, error) {
	owner, err := sqldb.Open(ctx, sqldb.Config{URL: url, MaxConns: 2})
	if err != nil {
		return 0, err
	}
	defer owner.Close()
	return migrate.Migrate(ctx, owner)
}

// schedule enqueues cron slots on every replica. The unique slot row makes
// extra inserts no-ops, so no leader election is needed.
func schedule(ctx context.Context, log *slog.Logger, pool *sqldb.Pool) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		slot := time.Now().UTC().Truncate(time.Hour)
		for _, kind := range []string{"sessions.sweep", "expired.sweep"} {
			if err := jobs.EnqueueSlot(ctx, pool, kind, slot); err != nil && ctx.Err() == nil {
				log.ErrorContext(ctx, "schedule", "kind", kind, "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// newModel returns nil when LLM_PROVIDER is none. The client skips the
// SSRF-blocking dialer of safehttp: LLM_BASE_URL is operator config, and a
// local Kronk or vLLM server is on a private address on purpose.
func newModel(cfg Config) agent.Model {
	client := otel.HTTPClient(cfg.LLM.Timeout)
	switch cfg.LLM.Provider {
	case "openai":
		return openaicompat.New(openaicompat.Config{
			BaseURL: cfg.LLM.BaseURL, APIKey: cfg.LLM.APIKey, Model: cfg.LLM.Model, Client: client,
		})
	case "anthropic":
		return anthropic.New(anthropic.Config{
			BaseURL: cfg.LLM.BaseURL, APIKey: cfg.LLM.APIKey, Model: cfg.LLM.Model, Client: client,
		})
	}
	return nil
}

func projectCreated(ctx context.Context, j jobs.Job) error {
	var p projectapp.CreatedPayload
	if err := json.Unmarshal(j.Payload, &p); err != nil {
		return jobs.Permanent(fmt.Errorf("project.created payload: %w", err))
	}
	otel.AddEvent(ctx,
		attribute.String("app.event", projectapp.CreatedJob),
		attribute.String("app.project_id", p.ProjectID.String()),
	)
	return nil
}
