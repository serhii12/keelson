package tests

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/app/sdk/mux"
	"github.com/serhii12/keelson/business/domain/agentbus/agents/projectsummarizer"
	"github.com/serhii12/keelson/business/domain/userbus"
	"github.com/serhii12/keelson/business/domain/webhookbus"
	"github.com/serhii12/keelson/business/domain/webhookbus/deliverer"
	"github.com/serhii12/keelson/business/sdk/jobs"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/foundation/fakeidp"
	"github.com/serhii12/keelson/foundation/webhook"
)

type createdHook struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}

func Test_WebhookSecretShownOnce(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice, bob := env.SignUp("alice"), env.SignUp("bob")
	if err := env.Users.Invite(t.Context(), userbus.Grant{TenantID: alice.TenantID, UserID: bob.User.ID, Role: userbus.RoleMember, By: alice.User.ID}); err != nil {
		t.Fatal(err)
	}
	body := `{"url":"https://hooks.example.test/in","events":["agent_run.finished"]}`

	member := env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/webhook-subscriptions", Body: body,
		Bearer: mcpTokenFor(t, env, "bob", alice.TenantID.String(), apitest.APIAudience),
	})
	if member.Code != http.StatusForbidden {
		t.Fatalf("a member created a webhook that sends tenant events out: %d %s", member.Code, member.Body)
	}

	w := env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/webhook-subscriptions", Cookie: alice.Cookie, Body: body,
		Headers: map[string]string{"Idempotency-Key": "hook-1"},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	created := decode[createdHook](t, w.Body.Bytes())
	if !strings.HasPrefix(created.Secret, "whsec_") {
		t.Fatalf("the create response must hold the secret: %s", w.Body)
	}

	c := newMCP(t, env.Handler, mcpToken(t, env, "alice", "", allScopes...), "?toolsets=admin")
	c.headers = map[string]string{"Idempotency-Key": "hook-2"}
	_, res := c.callConfirmed("create_webhook_subscription", body)
	viaMCP := decode[createdHook](t, res.StructuredContent)

	list := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/webhook-subscriptions", Cookie: alice.Cookie})
	var stored, keys int
	for _, secret := range []string{created.Secret, viaMCP.Secret} {
		if strings.Contains(list.Body.String(), secret) || strings.Contains(env.Logs(), secret) {
			t.Errorf("the secret leaked into a list or a log")
		}
		var rows int
		err := sqldb.InTenantTx(t.Context(), env.DB.Pool, alice.TenantID, func(tx pgx.Tx) error {
			return tx.QueryRow(t.Context(),
				`SELECT (SELECT count(*) FROM webhook_subscriptions WHERE position($1::bytea in secret) > 0),
				        (SELECT count(*) FROM idempotency_keys WHERE position($1::bytea in response_body) > 0),
				        (SELECT count(*) FROM webhook_subscriptions)`,
				[]byte(secret)).Scan(&stored, &keys, &rows)
		})
		if err != nil || rows != 2 {
			t.Fatalf("read the tenant's rows: %v, %d subscriptions", err, rows)
		}
		if stored != 0 || keys != 0 {
			t.Errorf("the plain secret is stored: %d subscription rows, %d idempotency rows", stored, keys)
		}
	}
}

// mcpTokenFor mints a token for audience in the tenant org.
func mcpTokenFor(t *testing.T, env *apitest.Env, sub, org, audience string) string {
	t.Helper()
	now := time.Now()
	tok, err := fakeidp.Sign(fakeidp.RS256(env.IdP.PrivateKey()), env.IdP.KeyID(), "at+jwt", fakeidp.Claims{
		Issuer: env.IdPURL, Subject: sub, Audience: audience, ClientID: "test-client", Scope: strings.Join(allScopes, " "),
		OrgID: org, IssuedAt: now.Unix(), Expiry: now.Add(5 * time.Minute).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

type receiver struct {
	mu     sync.Mutex
	status int
	bodies [][]byte
	sigs   []string
}

func (r *receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		body = nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.bodies = append(r.bodies, body)
	r.sigs = append(r.sigs, req.Header.Get("Webhook-Signature"))
	w.WriteHeader(r.status)
}

func Test_WebhookDeliveredSignedThenDead(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithAgents(projectsummarizer.Name))
	alice := env.SignUp("alice")
	rec := &receiver{status: http.StatusOK}
	srv := httptest.NewTLSServer(rec)
	t.Cleanup(srv.Close)

	w := env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/webhook-subscriptions", Cookie: alice.Cookie,
		Body: `{"url":"` + srv.URL + `/hook","events":["agent_run.finished"]}`,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	secret := decode[createdHook](t, w.Body.Bytes()).Secret

	cancelRun := func() {
		t.Helper()
		r := env.Do(apitest.Request{
			Method: http.MethodPost, Path: "/api/v1/agent-runs", Cookie: alice.Cookie,
			Body: `{"agent":"project-summarizer","input":"x"}`,
		})
		id := decode[struct {
			ID string `json:"id"`
		}](t, r.Body.Bytes()).ID
		if c := env.Do(apitest.Request{Method: http.MethodPost, Path: "/api/v1/agent-runs/" + id + "/cancel", Cookie: alice.Cookie}); c.Code != http.StatusOK {
			t.Fatalf("cancel: %d %s", c.Code, c.Body)
		}
	}
	box, _, err := mux.Keys(apitest.AppKey)
	if err != nil {
		t.Fatal(err)
	}
	queue := jobs.New(env.DB.Pool, slog.New(slog.DiscardHandler), true)
	admin := env.DB.Admin(t)
	queue.Handle(webhookbus.DeliverJob, deliverer.New(env.DB.Pool, box, webhook.Sender{Client: srv.Client()}).Handle)
	run := func() {
		t.Helper()
		if _, err := admin.Exec(t.Context(), `UPDATE jobs SET run_at = now() WHERE kind = 'webhook.deliver' AND status = 'queued'`); err != nil {
			t.Fatal(err)
		}
		for {
			found, err := queue.RunOne(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if !found {
				return
			}
		}
	}

	cancelRun()
	run()
	if len(rec.bodies) != 1 {
		t.Fatalf("want one delivery, got %d", len(rec.bodies))
	}
	if err := webhook.Verify([]byte(secret), rec.sigs[0], rec.bodies[0], time.Now(), time.Minute); err != nil {
		t.Fatalf("the delivery does not verify with the subscription secret: %v", err)
	}
	if !bytes.Contains(rec.bodies[0], []byte(`"type":"agent_run.finished"`)) || bytes.Contains(rec.bodies[0], []byte(`"input"`)) {
		t.Errorf("unexpected event body: %s", rec.bodies[0])
	}

	rec.status = http.StatusInternalServerError
	cancelRun()
	if _, err := admin.Exec(t.Context(), `UPDATE jobs SET max_attempts = 2 WHERE kind = 'webhook.deliver' AND status = 'queued'`); err != nil {
		t.Fatal(err)
	}
	run()
	run()
	var status string
	if err := admin.QueryRow(t.Context(), `SELECT status FROM jobs WHERE kind = 'webhook.deliver' ORDER BY created_at DESC LIMIT 1`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if len(rec.bodies) != 3 || status != "dead" {
		t.Fatalf("a failing receiver must get retries, then the job goes dead: %d deliveries, status %s", len(rec.bodies), status)
	}
	if got := lastAudit(t, env, alice.TenantID, "webhook.delivery"); got.ActorKind != "service" || got.ClientID != deliverer.ClientID {
		t.Errorf("the dead delivery audit = %s/%s, want service/%s", got.ActorKind, got.ClientID, deliverer.ClientID)
	}
}
