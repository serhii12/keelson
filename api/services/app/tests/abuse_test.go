package tests

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/mux"
	"github.com/serhii12/keelson/business/domain/agentbus/agents/projectsummarizer"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/foundation/webhook"
)

func Test_RateLimits(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithLimits(mux.Limits{
		IPPerSecond: 1000, IPBurst: 1000,
		SignInPerSecond: 0.01, SignInBurst: 2,
		AccountPerSecond: 0.01, AccountBurst: 3,
	}))
	alice := env.SignUp("alice")
	bob := env.SignUp("bob")

	var codes []int
	for range 5 {
		codes = append(codes, env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects", Cookie: alice.Cookie}).Code)
	}
	if codes[2] != http.StatusOK || codes[3] != http.StatusTooManyRequests {
		t.Fatalf("account limit: got %v", codes)
	}

	w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects", Cookie: alice.Cookie})
	if s, err := strconv.Atoi(w.Header().Get("Retry-After")); err != nil || s < 1 {
		t.Fatalf("429 needs Retry-After in seconds, got %q", w.Header().Get("Retry-After"))
	}
	if w.Header().Get("RateLimit-Limit") != "3" || w.Header().Get("RateLimit-Remaining") != "0" || w.Header().Get("RateLimit-Reset") == "" {
		t.Fatalf("429 needs the RateLimit fields, got %v", w.Header())
	}

	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects", Cookie: bob.Cookie}); w.Code != http.StatusOK {
		t.Fatalf("one noisy account must not limit another: got %d", w.Code)
	}

	for i := range 3 {
		w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/auth/login"})
		if want := map[bool]int{true: http.StatusSeeOther, false: http.StatusTooManyRequests}[i < 2]; w.Code != want {
			t.Fatalf("sign-in attempt %d: want %d, got %d", i+1, want, w.Code)
		}
	}
}

func Test_UnknownPathsCountTowardTheIPLimit(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"/api/v1/no-such-thing", "/projects/some/screen"} {
		env := apitest.New(t, apitest.WithLimits(mux.Limits{IPPerSecond: 0.01, IPBurst: 2}))
		var codes []int
		for range 3 {
			codes = append(codes, env.Do(apitest.Request{Method: http.MethodGet, Path: path}).Code)
		}
		if codes[2] != http.StatusTooManyRequests {
			t.Errorf("%s: the third request over a burst of 2 must get 429, got %v", path, codes)
		}
	}
}

func Test_ClientRateLimit(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithLimits(mux.Limits{
		IPPerSecond: 1000, IPBurst: 1000, SignInPerSecond: 1000, SignInBurst: 1000,
		AccountPerSecond: 1000, AccountBurst: 1000,
		ClientPerSecond: 0.01, ClientBurst: 2,
	}))
	alice := env.SignUp("alice")
	list := func(r apitest.Request) int {
		r.Method, r.Path = http.MethodGet, "/api/v1/projects"
		return env.Do(r).Code
	}

	token := env.Bearer(alice, "projects:read")
	if codes := []int{list(apitest.Request{Bearer: token}), list(apitest.Request{Bearer: token}), list(apitest.Request{Bearer: token})}; codes[1] != http.StatusOK || codes[2] != http.StatusTooManyRequests {
		t.Fatalf("one client over its bucket: got %v, want 200 200 429", codes)
	}
	if code := list(apitest.Request{Bearer: delegated(t, env, "other-client", "projects:read")}); code != http.StatusOK {
		t.Fatalf("another client of the same tenant: want 200, got %d", code)
	}
	if code := list(apitest.Request{Cookie: alice.Cookie}); code != http.StatusOK {
		t.Fatalf("the browser session has no client bucket: want 200, got %d", code)
	}
}

func Test_ActiveAgentRunsPerTenantAreCapped(t *testing.T) {
	t.Parallel()
	limits := mux.Limits{
		IPPerSecond: 1000, IPBurst: 1000, SignInPerSecond: 1000, SignInBurst: 1000, AccountPerSecond: 1000, AccountBurst: 1000,
		ClientPerSecond: 1000, ClientBurst: 1000, ActiveAgentRuns: 2,
	}
	env := apitest.New(t, apitest.WithAgents(projectsummarizer.Name), apitest.WithLimits(limits))
	mallory, alice := env.SignUp("mallory"), env.SignUp("alice")
	start := func(p apitest.Person) *httptest.ResponseRecorder {
		return env.Do(apitest.Request{Method: http.MethodPost, Path: "/api/v1/agent-runs", Cookie: p.Cookie, Body: `{"agent":"project-summarizer","input":"go"}`})
	}

	for range 2 {
		if w := start(mallory); w.Code != http.StatusAccepted {
			t.Fatalf("a run under the cap: want 202, got %d %s", w.Code, w.Body)
		}
	}
	if w := start(mallory); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), `"hint"`) {
		t.Fatalf("a run over the tenant's cap: want 429 with Retry-After and a hint, got %d %s", w.Code, w.Body)
	}
	if w := start(alice); w.Code != http.StatusAccepted {
		t.Fatalf("another tenant's run must not count against the cap: %d %s", w.Code, w.Body)
	}
}

func Test_Idempotency(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")

	var last http.Header
	post := func(key, body string) (int, string, string) {
		w := env.Do(apitest.Request{
			Method: http.MethodPost, Path: "/api/v1/projects", Cookie: alice.Cookie, Body: body,
			Headers: map[string]string{"Idempotency-Key": key},
		})
		last = w.Header()
		return w.Code, w.Body.String(), w.Header().Get("Idempotent-Replayed")
	}

	c1, b1, _ := post("k-1", `{"name":"once"}`)
	first := last
	c2, b2, replayed := post("k-1", `{"name":"once"}`)
	if c1 != http.StatusCreated || c2 != c1 || b2 != b1 || replayed != "true" {
		t.Fatalf("replay: first %d %s, second %d %s replayed=%q", c1, b1, c2, b2, replayed)
	}
	for _, h := range []string{"Location", "ETag"} {
		if first.Get(h) == "" || last.Get(h) != first.Get(h) {
			t.Errorf("a replay must repeat %s: first %q, replay %q", h, first.Get(h), last.Get(h))
		}
	}

	if c, _, _ := post("k-1", `{"name":"different"}`); c != http.StatusUnprocessableEntity {
		t.Fatalf("same key, different body: want 422, got %d", c)
	}

	if c, _, _ := post("k-2", `{"name":""}`); c != http.StatusBadRequest {
		t.Fatalf("invalid body: want 400, got %d", c)
	}
	if c, _, _ := post("k-2", `{"name":"fixed"}`); c != http.StatusCreated {
		t.Fatalf("a failed request must not burn its key: got %d", c)
	}

	w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects", Cookie: alice.Cookie})
	if n := len(decode[projectPage](t, w.Body.Bytes()).Items); n != 2 {
		t.Fatalf("want exactly 2 projects, got %d", n)
	}
}

func Test_IdempotencyInProgress409(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")

	// This transaction holds the key's row lock, as a slow first request would.
	ctx := t.Context()
	tx, err := env.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := tx.Rollback(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	}()
	if _, err := tx.Exec(ctx, "SELECT set_config('app.tenant_id', $1, true)", alice.TenantID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO idempotency_keys (tenant_id, user_id, key, request_hash, status) VALUES ($1, $2, 'k-slow', '\x00', 'running')`,
		alice.TenantID, alice.User.ID); err != nil {
		t.Fatal(err)
	}

	w := env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/projects", Cookie: alice.Cookie, Body: `{"name":"x"}`,
		Headers: map[string]string{"Idempotency-Key": "k-slow"},
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("retry while the first request runs: want 409, got %d", w.Code)
	}
}

func Test_Webhooks(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)

	body := `{"id":"evt_1","type":"invoice.paid"}`
	send := func(sig, b string) (int, string) {
		w := env.Do(apitest.Request{
			Method: http.MethodPost, Path: "/hooks/demo", Body: b,
			Headers: map[string]string{"Webhook-Signature": sig, "Sec-Fetch-Site": "cross-site"},
		})
		return w.Code, w.Body.String()
	}
	key := []byte(apitest.WebhookKey)
	now := time.Now()

	if c, b := send(webhook.Sign(key, now, []byte(body)), body); c != 200 || b != `{"status":"accepted"}` {
		t.Fatalf("valid: %d %s", c, b)
	}
	if c, b := send(webhook.Sign(key, now, []byte(body)), body); c != 200 || b != `{"status":"duplicate"}` {
		t.Fatalf("redelivery: %d %s", c, b)
	}
	if c, _ := send(webhook.Sign(key, now, []byte(body)), `{"id":"evt_2"}`); c != 400 {
		t.Fatalf("tampered body: want 400, got %d", c)
	}
}

func Test_RequestDeadlineSparesEventStreams(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithRequestTimeout(300*time.Millisecond), apitest.WithAgents(projectsummarizer.Name))
	alice := env.SignUp("alice")
	p := createProject(t, env, alice, "Locked")
	ctx := t.Context()

	tx, err := env.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := tx.Rollback(context.WithoutCancel(ctx)); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Error(err)
		}
	}()
	if err := sqldb.SetTenant(ctx, tx, alice.TenantID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT id FROM projects WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, alice.TenantID, p.ID); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	w := env.Do(apitest.Request{
		Method: http.MethodPatch, Path: "/api/v1/projects/" + p.ID, Cookie: alice.Cookie, Body: `{"name":"waits"}`,
		Headers: map[string]string{"If-Match": `"1"`}, Timeout: 5 * time.Second,
	})
	if took := time.Since(start); w.Code != http.StatusServiceUnavailable || took > 2*time.Second {
		t.Fatalf("an update stuck on a row lock: got %d after %s, want 503 near the 300ms deadline", w.Code, took)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	runID := startRun(t, env, alice.Cookie)
	finish := time.AfterFunc(1200*time.Millisecond, func() {
		err := sqldb.InTenantTx(context.Background(), env.DB.Pool, alice.TenantID, func(tx pgx.Tx) error {
			_, err := tx.Exec(context.Background(), `UPDATE agent_runs SET status = 'done' WHERE tenant_id = $1 AND id = $2`, alice.TenantID, runID)
			return err
		})
		if err != nil {
			t.Error(err)
		}
	})
	defer finish.Stop()
	w = env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/agent-runs/" + runID + "/events", Cookie: alice.Cookie, Timeout: 5 * time.Second})
	if !strings.Contains(w.Body.String(), "event: run.finished") {
		t.Fatalf("the request deadline cut the event stream before the run finished:\n%s", w.Body)
	}
}

// stalled is a body that stops arriving, as on a read timeout.
type stalled struct{}

func (stalled) Read([]byte) (int, error) { return 0, os.ErrDeadlineExceeded }

func Test_StalledBodyIsABadRequestNotTooLarge(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")
	for _, tc := range []struct {
		path    string
		headers map[string]string
		cookie  bool
	}{
		{"/hooks/demo", map[string]string{"Webhook-Signature": "t=1,v1=00"}, false},
		{"/api/v1/projects", map[string]string{"Idempotency-Key": "k-stalled", "X-CSRF-Protection": "1"}, true},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, apitest.Origin+tc.path, stalled{})
		req.Header.Set("Content-Type", "application/json")
		for k, v := range tc.headers {
			req.Header.Set(k, v)
		}
		if tc.cookie {
			req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: alice.Cookie}) //nolint:gosec // a request cookie sends only name and value
		}
		w := httptest.NewRecorder()
		env.Handler.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("POST %s with a stalled body: want 400, got %d %s", tc.path, w.Code, w.Body)
		}
	}
}
