package tests

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/app/sdk/mux"
	"github.com/serhii12/keelson/business/domain/agentbus"
	"github.com/serhii12/keelson/business/domain/agentbus/agents"
	"github.com/serhii12/keelson/business/domain/agentbus/agents/projectsummarizer"
	"github.com/serhii12/keelson/business/domain/agentbus/runner"
	"github.com/serhii12/keelson/business/domain/userbus"
	"github.com/serhii12/keelson/business/sdk/agent"
	"github.com/serhii12/keelson/business/sdk/jobs"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/foundation/fakeidp"
	"github.com/serhii12/keelson/foundation/llm"
)

type auditRow struct {
	ActorKind  string
	ClientID   string
	AgentRunID *uuid.UUID
}

func lastAudit(t *testing.T, env *apitest.Env, tenantID uuid.UUID, action string) auditRow {
	t.Helper()
	var r auditRow
	err := sqldb.InTenantTx(t.Context(), env.DB.Pool, tenantID, func(tx sqldb.Tx) error {
		return tx.QueryRow(t.Context(),
			`SELECT actor_kind, client_id, agent_run_id FROM audit_events WHERE tenant_id = $1 AND action = $2 ORDER BY created_at DESC, id DESC LIMIT 1`,
			tenantID, action).Scan(&r.ActorKind, &r.ClientID, &r.AgentRunID)
	})
	if err != nil {
		t.Fatalf("audit row %s: %v", action, err)
	}
	return r
}

// delegated mints a token in which an agent acts for alice, as RFC 8693 token exchange issues it.
func delegated(t *testing.T, env *apitest.Env, azp, scopes string) string {
	t.Helper()
	now := time.Now()
	tok, err := fakeidp.Sign(fakeidp.RS256(env.IdP.PrivateKey()), env.IdP.KeyID(), "at+jwt", fakeidp.Claims{
		Issuer: env.IdPURL, Subject: "alice", Audience: apitest.APIAudience, AZP: azp, Scope: scopes,
		Act:      &fakeidp.Actor{Sub: "agent:helper", Act: &fakeidp.Actor{Sub: "agent:orchestrator"}},
		IssuedAt: now.Unix(), Expiry: now.Add(5 * time.Minute).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func Test_AuditRecordsActor(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")

	for _, tc := range []struct {
		name, bearer, kind, client string
	}{
		{"person", env.Bearer(alice, "projects:read", "projects:write"), "human", apitest.ClientID},
		{"delegated-agent", delegated(t, env, "helper-client", "projects:read projects:write"), "agent", "helper-client"},
	} {
		w := env.Do(apitest.Request{Method: http.MethodPost, Path: "/api/v1/projects", Bearer: tc.bearer, Body: `{"name":"` + tc.name + `"}`})
		if w.Code != http.StatusCreated {
			t.Fatalf("%s create: %d %s", tc.name, w.Code, w.Body)
		}
		if got := lastAudit(t, env, alice.TenantID, "project.create"); got.ActorKind != tc.kind || got.ClientID != tc.client {
			t.Errorf("%s: audit actor = %s/%s, want %s/%s", tc.name, got.ActorKind, got.ClientID, tc.kind, tc.client)
		}
	}
}

func Test_AgentCannotRunCallsThatNeedApprovalOverREST(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")
	p := createProject(t, env, alice, "Keep")
	agent := delegated(t, env, "helper-client", "projects:read projects:write")

	w := env.Do(apitest.Request{Method: http.MethodDelete, Path: "/api/v1/projects/" + p.ID, Bearer: agent})
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"hint"`) {
		t.Fatalf("an agent token deleted over REST with no approval: want 403 with a hint, got %d %s", w.Code, w.Body)
	}
	if r := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects/" + p.ID, Cookie: alice.Cookie}); r.Code != http.StatusOK {
		t.Fatalf("the project is gone after the refused agent delete: %d", r.Code)
	}
	if w := env.Do(apitest.Request{
		Method: http.MethodPatch, Path: "/api/v1/projects/" + p.ID, Bearer: agent, Body: `{"name":"Renamed"}`,
		Headers: map[string]string{"If-Match": `"1"`},
	}); w.Code != http.StatusOK {
		t.Fatalf("a low-stakes reversible update by an agent: want 200, got %d %s", w.Code, w.Body)
	}
}

func Test_AgentCannotApproveToolCalls(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithAgents(projectsummarizer.Name))
	alice := env.SignUp("alice")

	w := env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/agent-runs", Cookie: alice.Cookie,
		Body: `{"agent":"project-summarizer","input":"delete the old project"}`,
	})
	if w.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	runID := decode[struct {
		ID string `json:"id"`
	}](t, w.Body.Bytes()).ID

	approvalID := uuid.NewV7()
	err := sqldb.InTenantTx(t.Context(), env.DB.Pool, alice.TenantID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), `UPDATE agent_runs SET status = 'waiting_approval' WHERE tenant_id = $1 AND id = $2`, alice.TenantID, runID); err != nil {
			return err
		}
		_, err := tx.Exec(t.Context(), `INSERT INTO agent_approvals (id, tenant_id, run_id, tool_call_id, tool, arguments, status, created_at)
			VALUES ($1, $2, $3, 'call-1', 'delete_project', '{}', 'pending', now())`, approvalID, alice.TenantID, runID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	decide := apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/agent-runs/" + runID + "/approvals",
		Body: `{"approval_id":"` + approvalID.String() + `","approved":true}`,
	}
	// Software that holds Alice's bearer token is not Alice at the screen.
	for name, bearer := range map[string]string{
		"delegated agent":        delegated(t, env, "helper-client", "agents:run"),
		"bearer token, no actor": env.Bearer(alice, "agents:run"),
	} {
		decide.Bearer = bearer
		if refused := env.Do(decide); refused.Code != http.StatusForbidden {
			t.Fatalf("%s approved a tool call: want 403, got %d %s", name, refused.Code, refused.Body)
		}
	}

	decide.Bearer, decide.Cookie = "", alice.Cookie
	w = env.Do(decide)
	if w.Code != http.StatusOK {
		t.Fatalf("the person's approval after the refused agent: want 200, got %d %s", w.Code, w.Body)
	}
	if got := decode[struct {
		Approvals []struct {
			Status string `json:"status"`
		} `json:"approvals"`
	}](t, w.Body.Bytes()); len(got.Approvals) != 1 || got.Approvals[0].Status != "approved" {
		t.Fatalf("approvals = %+v, want one approved by the person", got.Approvals)
	}
}

// renamer calls update_project once and then answers.
type renamer struct {
	id      string
	version int
	calls   int
}

func (m *renamer) Chat(context.Context, llm.Request) (llm.Response, error) {
	m.calls++
	if m.calls > 1 {
		return llm.Response{Message: llm.Message{Role: llm.RoleAssistant, Content: "renamed"}}, nil
	}
	args := `{"id":"` + m.id + `","version":` + strconv.Itoa(m.version) + `,"name":"Renamed by agent"}`
	return llm.Response{Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{{ID: "call-1", Name: "update_project", Arguments: args}}}}, nil
}

func Test_AgentToolWritesAreAudited(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithAgents(projectsummarizer.Name))
	alice := env.SignUp("alice")
	p := createProject(t, env, alice, "Apollo")

	w := env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/agent-runs", Cookie: alice.Cookie,
		Body: `{"agent":"project-summarizer","input":"rename Apollo"}`,
	})
	if w.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	runID := decode[struct {
		ID string `json:"id"`
	}](t, w.Body.Bytes()).ID

	reg, err := mux.Registry(nil)
	if err != nil {
		t.Fatal(err)
	}
	turns := runner.New(runner.Config{
		Pool: env.DB.Pool, Model: &renamer{id: p.ID, version: p.Version}, Agents: agents.All(), Actions: reg,
		Caps: agent.Caps{MaxTurns: 4, MaxToolCallsPerTurn: 4, MaxOutputTokens: 100, ToolTimeout: 5 * time.Second},
	})
	queue := jobs.New(env.DB.Pool, slog.New(slog.DiscardHandler), true)
	queue.Handle(agentbus.TurnJob, turns.Handle)
	for range 10 {
		found, err := queue.RunOne(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !found {
			break
		}
	}

	w = env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects/" + p.ID, Cookie: alice.Cookie})
	if got := decode[project](t, w.Body.Bytes()); got.Name != "Renamed by agent" {
		t.Fatalf("the agent's update did not apply: %s", w.Body)
	}
	got := lastAudit(t, env, alice.TenantID, "project.update")
	if got.ActorKind != "agent" || got.AgentRunID == nil || got.AgentRunID.String() != runID {
		t.Fatalf("audit = %s run %v, want agent with run %s", got.ActorKind, got.AgentRunID, runID)
	}
}

func Test_DenialsAndMembershipChangesAreAudited(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice, bob := env.SignUp("alice"), env.SignUp("bob")
	admin := env.DB.Admin(t)
	ctx := t.Context()

	type row struct {
		tenant, user               *uuid.UUID
		action, outcome, ip, sub   string
		userAgent, trace, clientID string
	}
	rows := func(action string) []row {
		t.Helper()
		rs, err := admin.Query(ctx, `SELECT tenant_id, user_id, action, outcome, ip, subject, user_agent, trace_id, client_id
			FROM audit_events WHERE action = $1 ORDER BY created_at, id`, action)
		if err != nil {
			t.Fatal(err)
		}
		out, err := pgx.CollectRows(rs, func(r pgx.CollectableRow) (row, error) {
			var x row
			scanErr := r.Scan(&x.tenant, &x.user, &x.action, &x.outcome, &x.ip, &x.sub, &x.userAgent, &x.trace, &x.clientID)
			return x, scanErr
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	badToken := "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJtYWxsb3J5In0.c2lnbmF0dXJl" //nolint:gosec // a forged token the server must refuse
	for range 20 {
		if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects", Bearer: badToken}); w.Code != http.StatusUnauthorized {
			t.Fatalf("bad token: %d", w.Code)
		}
	}
	mcp := newMCP(t, env.Handler, badToken, "")
	if r := mcp.rpc("tools/list", nil); r.Status != http.StatusUnauthorized {
		t.Fatalf("bad MCP token: %d", r.Status)
	}
	denied := rows("auth.bearer")
	if len(denied) == 0 || len(denied) > 5 {
		t.Fatalf("bearer 401s wrote %d audit rows, want at least one and at most the per-IP burst of 5", len(denied))
	}
	for _, r := range denied {
		if r.outcome != "denied" || r.ip != "192.0.2.1" || r.trace == "" || r.user != nil {
			t.Errorf("bearer denial row = %+v", r)
		}
		if strings.Contains(r.userAgent+r.sub+r.trace+r.clientID+r.outcome, "eyJ") {
			t.Error("the audit row holds the token")
		}
	}

	w := env.Do(apitest.Request{Method: http.MethodPost, Path: "/api/v1/projects", Bearer: env.Bearer(alice, "projects:read"), Body: `{"name":"x"}`})
	if w.Code != http.StatusForbidden {
		t.Fatalf("missing scope: %d", w.Code)
	}
	if scope := rows("auth.scope"); len(scope) != 1 || scope[0].tenant == nil || *scope[0].tenant != alice.TenantID || *scope[0].user != alice.User.ID {
		t.Errorf("scope 403 audit rows = %+v, want one for alice's tenant", scope)
	}

	if err := env.Users.Invite(ctx, userbus.Grant{TenantID: alice.TenantID, UserID: bob.User.ID, Role: userbus.RoleAdmin, By: alice.User.ID}); err != nil {
		t.Fatal(err)
	}
	if g := rows("membership.grant"); len(g) != 1 || *g[0].user != alice.User.ID || g[0].sub != bob.User.ID.String() || g[0].outcome != "admin" {
		t.Errorf("membership grant audit rows = %+v, want alice granting bob admin", g)
	}

	createProject(t, env, alice, "Apollo")
	if c := rows("project.create"); len(c) != 1 || c[0].ip != "192.0.2.1" {
		t.Errorf("project audit rows = %+v, want the client IP", c)
	}
}
