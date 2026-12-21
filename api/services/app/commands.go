package main

import (
	"cmp"
	"context"
	"encoding/hex"
	"encoding/json/jsontext"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	neturl "net/url"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/serhii12/keelson/api"
	"github.com/serhii12/keelson/app/domain/checkapp"
	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/mux"
	"github.com/serhii12/keelson/business/domain/projectbus"
	"github.com/serhii12/keelson/business/domain/projectbus/stores/projectdb"
	"github.com/serhii12/keelson/business/domain/userbus"
	"github.com/serhii12/keelson/business/domain/userbus/stores/userdb"
	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/business/sdk/migrate"
	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/business/types/name"
	"github.com/serhii12/keelson/foundation/mcpclient"
	"github.com/serhii12/keelson/foundation/web"
)

func openDB(ctx context.Context, url, setting string) (*pgxpool.Pool, error) {
	pool, err := sqldb.Open(ctx, sqldb.Config{URL: url, MaxConns: 2})
	if err == nil {
		err = sqldb.StatusCheck(ctx, pool, 5*time.Second)
		if err != nil {
			pool.Close()
		}
	}
	if err != nil {
		return nil, &cliError{
			Code: "unavailable", Message: "Postgres at " + setting + " (" + dbTarget(url) + ") did not answer: " + err.Error(),
			Hint: "Run make setup, or start Postgres with make dev-db, or set " + setting + ".", exit: exitFailure,
		}
	}
	return pool, nil
}

// dbTarget names the server and database of a Postgres URL as
// host:port/db, as role. It never holds the password.
func dbTarget(raw string) string {
	u, err := neturl.Parse(raw)
	if err != nil || u.Host == "" {
		return "an unreadable URL"
	}
	port := u.Port()
	if port == "" {
		port = "5432"
	}
	return u.Hostname() + ":" + port + "/" + strings.TrimPrefix(u.Path, "/") + " as " + u.User.Username()
}

type migrateResult struct {
	DryRun  bool     `json:"dry_run"`
	Pending []string `json:"pending"`
	Applied int      `json:"applied"`
}

func migrateFlags(fs *flag.FlagSet) func(env) error {
	dryRun := fs.Bool("dry-run", false, "list the pending migrations and apply none")
	return func(e env) error {
		if err := noArgs(e); err != nil {
			return err
		}
		cfg, err := loadConfig(e.lookup)
		if err != nil {
			return err
		}
		url := cfg.migrateURL()
		if cfg.Env == "production" {
			// The deploy hook passes the owner URL as DATABASE_URL to a
			// container of its own, so MIGRATE_DATABASE_URL may be empty.
			url = cmp.Or(cfg.DB.MigrateURL.Reveal(), cfg.DB.URL.Reveal())
			// The owner can turn row-level security off, so its password
			// must never cross the network in clear text.
			if errs := checkDatabaseURL("MIGRATE_DATABASE_URL", url); len(errs) > 0 {
				return &cliError{Code: "invalid_argument", Message: errors.Join(errs...).Error(), Hint: "Use the <db>_owner URL with a strong password and sslmode=require or verify-full.", exit: exitFailure}
			}
		}
		pool, err := openDB(e.ctx, url, "MIGRATE_DATABASE_URL")
		if err != nil {
			return err
		}
		defer pool.Close()

		pending, err := migrate.Pending(e.ctx, pool)
		if err != nil {
			return err
		}
		res := migrateResult{DryRun: *dryRun, Pending: []string{}}
		for _, f := range pending {
			res.Pending = append(res.Pending, f.Name)
		}
		if !*dryRun {
			if res.Applied, err = migrate.Migrate(e.ctx, pool); err != nil {
				return err
			}
			res.Pending = []string{}
		}
		return emit(e, res, func(w io.Writer) error {
			var msg string
			switch {
			case *dryRun && len(pending) == 0:
				msg = "No migration is pending."
			case *dryRun:
				msg = "Pending: " + strings.Join(res.Pending, ", ")
			default:
				msg = fmt.Sprintf("Applied %d migration(s). The database is current.", res.Applied)
			}
			_, err := fmt.Fprintln(w, msg)
			return err
		})
	}
}

// The fakeidp user that seed adds. make fakeidp signs her in.
const (
	seedSubject = "alice"
	seedEmail   = "alice@example.com"
	seedName    = "Alice"
)

var seedProjects = []string{"Apollo", "Gemini", "Mercury"}

type seedResult struct {
	DryRun   bool     `json:"dry_run"`
	User     string   `json:"user"`
	Tenant   string   `json:"tenant,omitempty"`
	Created  []string `json:"created"`
	Existing []string `json:"existing"`
}

func seedFlags(fs *flag.FlagSet) func(env) error {
	dryRun := fs.Bool("dry-run", false, "list what seed would add and write nothing")
	return func(e env) error {
		if err := noArgs(e); err != nil {
			return err
		}
		cfg, err := loadConfig(e.lookup)
		if err != nil {
			return err
		}
		if cfg.Env == "production" {
			return &cliError{Code: "permission_denied", Message: "seed is refused when APP_ENV is production.", Hint: "Seed only a dev or e2e database.", exit: exitFailure}
		}
		pool, err := openDB(e.ctx, cfg.DB.URL.Reveal(), "DATABASE_URL")
		if err != nil {
			return err
		}
		defer pool.Close()
		if cerr := migrate.Check(e.ctx, pool); cerr != nil {
			return &cliError{Code: "precondition_failed", Message: cerr.Error(), Hint: "Run app migrate first.", exit: exitFailure}
		}

		res, err := seed(e.ctx, pool, cfg.OIDC.Issuer, *dryRun)
		if err != nil {
			return err
		}
		return emit(e, res, func(w io.Writer) error {
			verb := "Created"
			if res.DryRun {
				verb = "Would create"
			}
			msg := verb + ": " + strings.Join(res.Created, ", ")
			if len(res.Created) == 0 {
				msg = "Nothing to add; the seed data is present."
			}
			_, err := fmt.Fprintf(w, "%s\nSign in as %s at the fake identity provider.\n", msg, seedSubject)
			return err
		})
	}
}

// seed adds what is missing and nothing else, so a second run changes nothing.
func seed(ctx context.Context, pool *pgxpool.Pool, issuer string, dryRun bool) (seedResult, error) {
	res := seedResult{DryRun: dryRun, User: seedSubject, Created: []string{}, Existing: []string{}}
	users := userbus.New(userdb.New(pool))

	u, err := users.QueryByIdentity(ctx, issuer, seedSubject)
	switch {
	case errors.Is(err, userbus.ErrNotFound) && dryRun:
		res.Created = append(res.Created, "user "+seedSubject, "tenant")
		for _, p := range seedProjects {
			res.Created = append(res.Created, "project "+p)
		}
		return res, nil
	case errors.Is(err, userbus.ErrNotFound):
		res.Created = append(res.Created, "user "+seedSubject, "tenant")
	case err != nil:
		return res, err
	default:
		res.Existing = append(res.Existing, "user "+seedSubject, "tenant")
	}

	var ms []userbus.Membership
	if dryRun {
		ms, err = users.Memberships(ctx, u.ID)
	} else {
		u, ms, err = users.SignIn(ctx, userbus.Identity{Issuer: issuer, Subject: seedSubject, Email: seedEmail, Name: seedName})
	}
	if err != nil {
		return res, err
	}
	i := slices.IndexFunc(ms, func(m userbus.Membership) bool { return m.Role == userbus.RoleOwner })
	if i < 0 {
		return res, fmt.Errorf("seed: %s owns no tenant", seedSubject)
	}
	tenant := ms[i]
	res.Tenant = tenant.TenantName

	err = sqldb.InTenantTx(ctx, pool, tenant.TenantID, func(tx pgx.Tx) error {
		projects := projectbus.New(projectdb.New(tx))
		for _, p := range seedProjects {
			found, _, qerr := projects.Query(ctx, tenant.TenantID, projectbus.Filter{NameContains: p}, projectbus.DefaultOrderBy, page.Page{Limit: page.MaxLimit})
			if qerr != nil {
				return qerr
			}
			if slices.ContainsFunc(found, func(f projectbus.Project) bool { return f.Name.String() == p }) {
				res.Existing = append(res.Existing, "project "+p)
				continue
			}
			res.Created = append(res.Created, "project "+p)
			if dryRun {
				continue
			}
			n, nerr := name.Parse(p)
			if nerr != nil {
				return nerr
			}
			if _, cerr := projects.Create(ctx, tenant.TenantID, projectbus.NewProject{OwnerID: u.ID, Name: n, Description: "Sample data from app seed."}); cerr != nil {
				return cerr
			}
		}
		return nil
	})
	return res, err
}

// inventory builds the handler without a database or a network call, to
// read its route list and registry.
func inventory(cfg Config) (*web.App, *action.Registry, error) {
	log := slog.New(slog.DiscardHandler)
	key, err := hex.DecodeString(cfg.AppKey.Reveal())
	if err != nil {
		return nil, nil, &cliError{Code: "invalid_argument", Message: "APP_KEY is not hex.", Hint: "Set APP_KEY to 64 hex characters.", exit: exitFailure}
	}
	box, _, err := mux.Keys(key)
	if err != nil {
		return nil, nil, err
	}
	reg, err := mux.Registry(box)
	if err != nil {
		return nil, nil, err
	}
	provider := auth.NewProvider(log, cfg.OIDC.Issuer)
	_, app, err := mux.WebAPI(mux.Config{
		Log: log, Tracer: noop.NewTracerProvider().Tracer(""), State: &checkapp.State{},
		Auth:     auth.New(log, nil, nil, auth.Config{Provider: provider, APIAudience: cfg.OIDC.APIAudience}),
		Provider: provider, Issuer: cfg.OIDC.Issuer, PublicOrigin: cfg.Web.PublicOrigin,
		AppKey: key, Dist: webDist, OpenAPI: api.OpenAPI, WebhookSecret: cfg.WebhookSecret,
		Agents: agentList(cfg),
	})
	return app, reg, err
}

// agentList names the agents that run, which is none without a model.
func agentList(cfg Config) []string {
	if cfg.LLM.Provider == "none" {
		return nil
	}
	return agentNames()
}

func routesFlags(*flag.FlagSet) func(env) error {
	return func(e env) error {
		if err := noArgs(e); err != nil {
			return err
		}
		cfg, err := loadConfig(e.lookup)
		if err != nil {
			return err
		}
		app, _, err := inventory(cfg)
		if err != nil {
			return err
		}
		routes := app.Routes()
		slices.SortFunc(routes, func(a, b web.Route) int { return strings.Compare(a.Path+" "+a.Method, b.Path+" "+b.Method) })
		return emit(e, routes, func(w io.Writer) error {
			rows := make([][]string, 0, len(routes))
			for _, r := range routes {
				rows = append(rows, []string{orDash(r.Method), r.Path, r.Access, orDash(r.Scope), orDash(r.Action)})
			}
			return table(w, "METHOD\tPATH\tACCESS\tSCOPE\tACTION", rows)
		})
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// actionDoc is one action as the CLI lists it.
type actionDoc struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Scope       string `json:"scope,omitempty"`
	Class       string `json:"class,omitempty"`
	Toolset     string `json:"toolset,omitempty"`
	// Approval says whether an agent call waits for a person. Local only.
	Approval *bool `json:"needs_approval,omitempty"`
	// Hints are the MCP tool annotations. Remote only.
	Hints *mcpclient.Annotations `json:"hints,omitempty"`
	Doors []string               `json:"doors,omitempty"`
	Input jsontext.Value         `json:"input_schema"`
}

func actionsFlags(fs *flag.FlagSet) func(env) error {
	remote := fs.Bool("remote", false, "list the tools that APP_TOKEN can call on the running app")
	url := fs.String("url", "", "base URL of the running app (default APP_URL, then PUBLIC_ORIGIN)")
	toolsets := fs.String("toolsets", "all", "with --remote, the comma-separated toolsets to list")
	return func(e env) error {
		if err := noArgs(e); err != nil {
			return err
		}
		cfg, err := loadConfig(e.lookup)
		if err != nil {
			return err
		}
		var docs []actionDoc
		if *remote {
			client, cerr := remoteClient(e, cfg, *url)
			if cerr != nil {
				return cerr
			}
			tools, terr := client.Tools(e.ctx, *toolsets)
			if terr != nil {
				return terr
			}
			for _, t := range tools {
				docs = append(docs, actionDoc{Name: t.Name, Title: t.Title, Description: t.Description, Hints: &t.Annotations, Input: t.InputSchema})
			}
		} else {
			_, reg, ierr := inventory(cfg)
			if ierr != nil {
				return ierr
			}
			for _, a := range reg.All() {
				i := a.Info
				doors := make([]string, 0, len(i.Doors))
				for _, d := range i.Doors {
					doors = append(doors, string(d))
				}
				docs = append(docs, actionDoc{
					Name: i.Name, Title: i.Title, Description: i.Description, Scope: i.Scope, Class: string(i.Class),
					Toolset: i.Toolset, Approval: new(i.Risk.NeedsApproval()), Doors: doors, Input: i.Input,
				})
			}
		}
		return emit(e, docs, func(w io.Writer) error {
			rows := make([][]string, 0, len(docs))
			for _, d := range docs {
				rows = append(rows, []string{d.Name, orDash(d.Scope), orDash(d.Class), d.Description})
			}
			return table(w, "ACTION\tSCOPE\tCLASS\tDESCRIPTION", rows)
		})
	}
}

// remoteClient reads the token from APP_TOKEN only, so it never shows in
// a process list or a shell history.
func remoteClient(e env, cfg Config, url string) (mcpclient.Client, error) {
	token, _ := e.lookup("APP_TOKEN")
	if token == "" {
		return mcpclient.Client{}, &cliError{
			Code: "unauthenticated", Message: "APP_TOKEN is not set.",
			Hint: "Set APP_TOKEN to an access token whose audience is the MCP endpoint URL. In development: export APP_TOKEN=$(bin/app token).", exit: exitFailure,
		}
	}
	if url == "" {
		url, _ = e.lookup("APP_URL")
	}
	if url == "" {
		url = cfg.Web.PublicOrigin
	}
	return mcpclient.Client{URL: strings.TrimSuffix(url, "/") + "/mcp", Token: token}, nil
}

func callFlags(fs *flag.FlagSet) func(env) error {
	args := fs.String("json", "{}", "the action's arguments as one JSON object; the output is always JSON")
	yes := fs.Bool("yes", false, "confirm a call that needs confirmation; without it such a call fails and changes nothing")
	dryRun := fs.Bool("dry-run", false, "check the arguments, scope and flags on the server and run nothing")
	url := fs.String("url", "", "base URL of the running app (default APP_URL, then PUBLIC_ORIGIN)")
	key := fs.String("idempotency-key", "", "a repeated write with the same key returns the first result")
	return func(e env) error {
		if len(e.args) != 1 {
			return usageError("call takes one action name.", "Run app actions to list the actions.")
		}
		if !jsontext.Value(*args).IsValid() {
			return usageError("--json is not valid JSON.", `Pass the arguments as one JSON object, for example --json '{"limit":5}'.`)
		}
		cfg, err := loadConfig(e.lookup)
		if err != nil {
			return err
		}
		client, err := remoteClient(e, cfg, *url)
		if err != nil {
			return err
		}
		out, err := client.Call(e.ctx, e.args[0], jsontext.Value(*args), mcpclient.CallOptions{Confirm: *yes, DryRun: *dryRun, IdempotencyKey: *key})
		if err != nil {
			return err
		}
		if len(out) == 0 {
			out = jsontext.Value("{}")
		}
		_, err = fmt.Fprintln(e.stdout, string(out))
		return err
	}
}

func openapiFlags(*flag.FlagSet) func(env) error {
	return func(e env) error {
		if err := noArgs(e); err != nil {
			return err
		}
		_, err := e.stdout.Write(api.OpenAPI)
		return err
	}
}

type versionInfo struct {
	SHA string `json:"sha"`
	Go  string `json:"go"`
}

func versionFlags(*flag.FlagSet) func(env) error {
	return func(e env) error {
		if err := noArgs(e); err != nil {
			return err
		}
		cfg, err := loadConfig(e.lookup)
		if err != nil {
			return err
		}
		v := versionInfo{SHA: cfg.GitSHA, Go: runtime.Version()}
		return emit(e, v, func(w io.Writer) error {
			_, err := fmt.Fprintf(w, "%s %s\n", v.SHA, v.Go)
			return err
		})
	}
}
