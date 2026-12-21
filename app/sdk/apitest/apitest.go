// Package apitest runs the full handler in process against a real Postgres
// database and a fake OIDC provider.
package apitest

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
	"uuid"

	"go.opentelemetry.io/otel/trace"

	"github.com/serhii12/keelson/app/domain/checkapp"
	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/mux"
	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/domain/auditbus/stores/auditdb"
	"github.com/serhii12/keelson/business/domain/sessionbus"
	"github.com/serhii12/keelson/business/domain/sessionbus/stores/sessiondb"
	"github.com/serhii12/keelson/business/domain/userbus"
	"github.com/serhii12/keelson/business/domain/userbus/stores/userdb"
	"github.com/serhii12/keelson/business/sdk/dbtest"
	"github.com/serhii12/keelson/foundation/fakeidp"
	"github.com/serhii12/keelson/foundation/logger"
	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/secret"
	"github.com/serhii12/keelson/foundation/web"
)

// Values the tests search for in logs to prove they never leak.
const (
	Origin       = "https://app.test"
	ClientID     = "keelson"
	ClientSecret = "client-secret-value-for-tests"
	APIAudience  = "keelson-api"
	WebhookKey   = "whsec-test-secret"
)

// AppKey seals webhook secrets and signs MCP state in tests.
var AppKey = []byte("apitest-app-key-0123456789abcdef")

// Env is one running app.
type Env struct {
	t        *testing.T
	DB       *dbtest.Database
	IdP      *fakeidp.IdP
	IdPURL   string
	Handler  http.Handler
	App      *web.App
	Users    *userbus.Business
	Sessions *sessionbus.Business
	State    *checkapp.State
	cfg      mux.Config
	logs     *syncBuffer
}

// Option changes the Env before it starts.
type Option func(*mux.Config)

// WithLimits replaces the rate limits.
func WithLimits(l mux.Limits) Option { return func(c *mux.Config) { c.Limits = l } }

// WithIssuer points OIDC discovery at issuer instead of the fake provider.
func WithIssuer(issuer string) Option {
	return func(c *mux.Config) { c.Provider = auth.NewProvider(c.Log, issuer) }
}

// WithTracer replaces the tracer that starts the root spans.
func WithTracer(t trace.Tracer) Option { return func(c *mux.Config) { c.Tracer = t } }

// WithAgents turns on agent runs for the named agents. No worker runs, so
// runs stay queued.
func WithAgents(names ...string) Option { return func(c *mux.Config) { c.Agents = names } }

// WithRequestTimeout sets the handler deadline.
func WithRequestTimeout(d time.Duration) Option { return func(c *mux.Config) { c.RequestTimeout = d } }

// WithOpenAPI sets the contract that /openapi.json and /llms.txt serve.
func WithOpenAPI(spec []byte) Option { return func(c *mux.Config) { c.OpenAPI = spec } }

// WithoutWebApp runs the app as a backend only, with no web app.
func WithoutWebApp() Option { return func(c *mux.Config) { c.Dist = nil } }

// WithCORS sets the allowed cross-origin list.
func WithCORS(origins ...string) Option { return func(c *mux.Config) { c.CORSOrigins = origins } }

// New starts the app.
func New(t *testing.T, opts ...Option) *Env {
	t.Helper()
	ctx := context.Background()

	db := dbtest.New(t)

	idp, err := fakeidp.New(fakeidp.Config{
		ClientID:     ClientID,
		ClientSecret: ClientSecret,
		RedirectURIs: []string{Origin + "/auth/callback"},
		APIAudience:  APIAudience,
		Users: []fakeidp.User{
			{Subject: "alice", Email: "alice@example.test", Name: "Alice"},
			{Subject: "bob", Email: "bob@example.test", Name: "Bob"},
			{Subject: "carol", Email: "carol@example.test", Name: "Carol"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	idpSrv := httptest.NewServer(idp)
	t.Cleanup(idpSrv.Close)
	idp.SetIssuer(idpSrv.URL)

	logs := &syncBuffer{}
	log := logger.New(logs, slog.LevelDebug, "test", otel.TraceID)
	t.Cleanup(func() {
		if t.Failed() {
			t.Log("app logs:\n" + logs.String())
		}
	})

	tp, err := otel.Init(ctx, otel.Config{ServiceName: "test", SampleRatio: 1})
	if err != nil {
		t.Fatal(err)
	}

	users := userbus.New(userdb.New(db.Pool))
	sessions := sessionbus.New(sessiondb.New(db.Pool), sessionbus.Config{Idle: 8 * time.Hour, Absolute: 7 * 24 * time.Hour, LoginTTL: 10 * time.Minute})
	audit := auditbus.New(auditdb.New(db.Pool))

	state := &checkapp.State{}
	state.SetMigrated()

	cfg := mux.Config{
		Log: log, Tracer: tp.Tracer, GitSHA: "0123456789abcdef0123456789abcdef01234567",
		Pool: db.Pool, State: state, Users: users, Sessions: sessions, Audit: audit,
		Provider: auth.NewProvider(log, idpSrv.URL), ClientID: ClientID, ClientSecret: secret.New(ClientSecret),
		PublicOrigin: Origin, SessionMaxAge: 7 * 24 * time.Hour, MaxBodyBytes: 64 << 10,
		Limits:        mux.Limits{IPPerSecond: 1000, IPBurst: 1000, SignInPerSecond: 1000, SignInBurst: 1000, AccountPerSecond: 1000, AccountBurst: 1000, ClientPerSecond: 1000, ClientBurst: 1000},
		WebhookSecret: secret.New(WebhookKey), AppKey: AppKey, Issuer: idpSrv.URL,
		Dist: fstest.MapFS{
			"index.html":    {Data: []byte("<!doctype html><div id=root></div>")},
			"assets/app.js": {Data: []byte("console.log(1)")},
		},
	}
	for _, o := range opts {
		o(&cfg)
	}
	cfg.Auth = auth.New(log, users, sessions, auth.Config{Provider: cfg.Provider, APIAudience: APIAudience})

	h, app, err := mux.WebAPI(cfg)
	if err != nil {
		t.Fatal(err)
	}

	return &Env{t: t, DB: db, IdP: idp, IdPURL: idpSrv.URL, Handler: h, App: app, Users: users, Sessions: sessions, State: state, cfg: cfg, logs: logs}
}

// Rebuild returns a new handler for the same database and identity
// provider with change applied to the config, for example a pool that
// logs in as another database role.
func (e *Env) Rebuild(change func(*mux.Config)) http.Handler {
	e.t.Helper()
	cfg := e.cfg
	change(&cfg)
	h, _, err := mux.WebAPI(cfg)
	if err != nil {
		e.t.Fatal(err)
	}
	return h
}

// Logs returns everything logged so far.
func (e *Env) Logs() string { return e.logs.String() }

// Person is a signed-up user with a personal tenant.
type Person struct {
	Subject  string
	User     userbus.User
	TenantID uuid.UUID
	Cookie   string
}

// SignUp creates the user and a browser session in their own tenant.
func (e *Env) SignUp(subject string) Person {
	e.t.Helper()
	ctx := context.Background()
	u, ms, err := e.Users.SignIn(ctx, userbus.Identity{Issuer: e.IdPURL, Subject: subject, Email: subject + "@example.test", Name: subject})
	if err != nil {
		e.t.Fatal(err)
	}
	token, _, err := e.Sessions.Create(ctx, u.ID, ms[0].TenantID)
	if err != nil {
		e.t.Fatal(err)
	}
	return Person{Subject: subject, User: u, TenantID: ms[0].TenantID, Cookie: token}
}

// SessionIn returns a session cookie for p in tenantID. p must be a member.
func (e *Env) SessionIn(p Person, tenantID uuid.UUID) string {
	e.t.Helper()
	token, _, err := e.Sessions.Create(context.Background(), p.User.ID, tenantID)
	if err != nil {
		e.t.Fatal(err)
	}
	return token
}

// Bearer mints an access token for p with scopes.
func (e *Env) Bearer(p Person, scopes ...string) string {
	e.t.Helper()
	tok, err := e.IdP.AccessToken(p.Subject, scopes, 5*time.Minute)
	if err != nil {
		e.t.Fatal(err)
	}
	return tok
}

// Request is a request to build and send.
type Request struct {
	Method  string
	Path    string
	Body    string
	Cookie  string
	Bearer  string
	Headers map[string]string
	// Timeout ends the request early, so an event stream that should have
	// been refused cannot hold the test.
	Timeout time.Duration
}

// Do sends r through the full handler.
func (e *Env) Do(r Request) *httptest.ResponseRecorder {
	e.t.Helper()
	var body io.Reader
	if r.Body != "" {
		body = strings.NewReader(r.Body)
	}
	ctx := e.t.Context()
	if r.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.Timeout)
		defer cancel()
	}
	req := httptest.NewRequestWithContext(ctx, r.Method, Origin+r.Path, body)
	if r.Body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if r.Cookie != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: r.Cookie}) //nolint:gosec // a request cookie sends only name and value
		req.Header.Set(auth.CSRFHeader, "1")
	}
	if r.Bearer != "" {
		req.Header.Set("Authorization", "Bearer "+r.Bearer)
	}
	for k, v := range r.Headers {
		if v == "" {
			req.Header.Del(k)
			continue
		}
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.Handler.ServeHTTP(w, req)
	return w
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
