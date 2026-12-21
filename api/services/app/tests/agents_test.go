package tests

import (
	"encoding/json/v2"
	"net/http"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/business/domain/agentbus/agents/projectsummarizer"
	"github.com/serhii12/keelson/business/domain/userbus"
	"github.com/serhii12/keelson/business/sdk/sqldb"
)

func Test_AgentRunsAreTenantScoped(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithAgents("project-summarizer"))
	alice := env.SignUp("alice")
	bob := env.SignUp("bob")

	w := env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/agent-runs", Cookie: alice.Cookie,
		Body: `{"agent":"project-summarizer","input":"summarize my projects"}`,
	})
	if w.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	var run struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &run); err != nil || run.ID == "" {
		t.Fatalf("start body: %s", w.Body)
	}
	missing := "01945a3c-0000-7000-8000-000000000000"

	for _, cred := range []apitest.Request{
		{Cookie: bob.Cookie},
		{Bearer: env.Bearer(bob, "agents:run")},
	} {
		for _, tc := range []struct{ method, suffix, body string }{
			{http.MethodGet, "", ""},
			{http.MethodPost, "/cancel", ""},
			{http.MethodPost, "/approvals", `{"approval_id":"` + missing + `","approved":true}`},
		} {
			do := func(id string) (int, string) {
				r := cred
				r.Method, r.Path, r.Body = tc.method, "/api/v1/agent-runs/"+id+tc.suffix, tc.body
				resp := env.Do(r)
				return resp.Code, stripTrace(resp.Body.String())
			}
			gotCode, gotBody := do(run.ID)
			wantCode, wantBody := do(missing)
			if gotCode != http.StatusNotFound || gotCode != wantCode || gotBody != wantBody {
				t.Errorf("%s %s other tenant: got %d %s, want the same as missing: %d %s", tc.method, tc.suffix, gotCode, gotBody, wantCode, wantBody)
			}
		}

		r := cred
		r.Method, r.Path = http.MethodGet, "/api/v1/agent-runs"
		if list := env.Do(r); list.Code != http.StatusOK || list.Body.String() != `{"items":[],"has_more":false}` {
			t.Errorf("list leaked another tenant's runs: %d %s", list.Code, list.Body)
		}
	}

	w = env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/agent-runs/" + run.ID, Cookie: alice.Cookie})
	if w.Code != http.StatusOK {
		t.Fatalf("owner lost access: %d %s", w.Code, w.Body)
	}
}

// pendingApproval puts the run in waiting_approval with one pending delete.
func pendingApproval(t *testing.T, env *apitest.Env, tenantID uuid.UUID, runID string) string {
	t.Helper()
	id := uuid.NewV7()
	err := sqldb.InTenantTx(t.Context(), env.DB.Pool, tenantID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), `UPDATE agent_runs SET status = 'waiting_approval' WHERE tenant_id = $1 AND id = $2`, tenantID, runID); err != nil {
			return err
		}
		_, err := tx.Exec(t.Context(), `INSERT INTO agent_approvals (id, tenant_id, run_id, tool_call_id, tool, arguments, status, created_at)
			VALUES ($1, $2, $3, 'call-1', 'delete_project', '{}', 'pending', now())`, id, tenantID, runID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return id.String()
}

func startRun(t *testing.T, env *apitest.Env, cookie string) string {
	t.Helper()
	w := env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/agent-runs", Cookie: cookie,
		Body: `{"agent":"project-summarizer","input":"delete the old project"}`,
	})
	if w.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	return decode[struct {
		ID string `json:"id"`
	}](t, w.Body.Bytes()).ID
}

func Test_AgentRunsBelongToTheirOwner(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithAgents(projectsummarizer.Name))
	alice, bob := env.SignUp("alice"), env.SignUp("bob")
	if err := env.Users.Invite(t.Context(), userbus.Grant{TenantID: alice.TenantID, UserID: bob.User.ID, Role: userbus.RoleMember, By: alice.User.ID}); err != nil {
		t.Fatal(err)
	}
	bobCookie := env.SessionIn(bob, alice.TenantID)
	org := alice.TenantID.String()

	aliceRun := startRun(t, env, alice.Cookie)
	approval := pendingApproval(t, env, alice.TenantID, aliceRun)
	missing := "01945a3c-0000-7000-8000-000000000000"

	for _, cred := range []apitest.Request{
		{Cookie: bobCookie},
		{Bearer: mcpTokenFor(t, env, "bob", org, apitest.APIAudience)},
	} {
		for _, tc := range []struct{ method, suffix, body string }{
			{http.MethodGet, "", ""},
			{http.MethodGet, "/events", ""},
			{http.MethodPost, "/cancel", ""},
			{http.MethodPost, "/approvals", `{"approval_id":"` + approval + `","approved":true}`},
			{http.MethodPost, "/feedback", `{"rating":"down"}`},
		} {
			do := func(id string) (int, string) {
				r := cred
				r.Method, r.Path, r.Body, r.Timeout = tc.method, "/api/v1/agent-runs/"+id+tc.suffix, tc.body, 2*time.Second
				resp := env.Do(r)
				return resp.Code, stripTrace(resp.Body.String())
			}
			gotCode, gotBody := do(aliceRun)
			wantCode, wantBody := do(missing)
			if gotCode != http.StatusNotFound || gotCode != wantCode || gotBody != wantBody {
				t.Errorf("member %s %s on the owner's run: got %d %s, want the same as missing: %d %s", tc.method, tc.suffix, gotCode, gotBody, wantCode, wantBody)
			}
		}
		r := cred
		r.Method, r.Path = http.MethodGet, "/api/v1/agent-runs"
		if list := env.Do(r); list.Code != http.StatusOK || list.Body.String() != `{"items":[],"has_more":false}` {
			t.Errorf("list showed the member another person's run: %d %s", list.Code, list.Body)
		}
	}

	mcp := newMCP(t, env.Handler, mcpToken(t, env, "bob", org, allScopes...), "?toolsets=all")
	if _, res := mcp.call("rate_agent_run", `{"run_id":"`+aliceRun+`","rating":"down"}`, nil); !res.IsError || !strings.Contains(texts(res), `"not_found"`) {
		t.Errorf("the member rated the owner's run through MCP: %s", texts(res))
	}

	var status, decision string
	var feedback int
	err := sqldb.InTenantTx(t.Context(), env.DB.Pool, alice.TenantID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(t.Context(), `SELECT status FROM agent_runs WHERE tenant_id = $1 AND id = $2`, alice.TenantID, aliceRun).Scan(&status); err != nil {
			return err
		}
		if err := tx.QueryRow(t.Context(), `SELECT status FROM agent_approvals WHERE tenant_id = $1 AND id = $2`, alice.TenantID, approval).Scan(&decision); err != nil {
			return err
		}
		return tx.QueryRow(t.Context(), `SELECT count(*) FROM agent_feedback WHERE tenant_id = $1`, alice.TenantID).Scan(&feedback)
	})
	if err != nil {
		t.Fatal(err)
	}
	if status != "waiting_approval" || decision != "pending" || feedback != 0 {
		t.Fatalf("the member changed the owner's run: status %s, approval %s, %d feedback rows", status, decision, feedback)
	}

	bobRun := startRun(t, env, bobCookie)
	bobApproval := pendingApproval(t, env, alice.TenantID, bobRun)
	path := "/api/v1/agent-runs/" + bobRun
	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: path, Cookie: alice.Cookie}); w.Code != http.StatusOK {
		t.Errorf("the tenant owner cannot read a member's run: %d %s", w.Code, w.Body)
	}
	w := env.Do(apitest.Request{Method: http.MethodPost, Path: path + "/approvals", Cookie: alice.Cookie, Body: `{"approval_id":"` + bobApproval + `","approved":true}`})
	if w.Code != http.StatusForbidden {
		t.Errorf("an admin approved a call that runs with another person's rights: want 403, got %d %s", w.Code, w.Body)
	}
	if w := env.Do(apitest.Request{Method: http.MethodPost, Path: path + "/cancel", Cookie: alice.Cookie}); w.Code != http.StatusOK {
		t.Errorf("the tenant owner cannot cancel a member's run: %d %s", w.Code, w.Body)
	}
}
