package tests

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/app/sdk/mux"
	"github.com/serhii12/keelson/business/domain/agentbus/agents/projectsummarizer"
	"github.com/serhii12/keelson/business/domain/userbus"
	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/business/types/feature"
)

// mcpWorld is one app with seed data and the callers the filter modes use.
type mcpWorld struct {
	env    *apitest.Env
	owner  apitest.Person
	member apitest.Person
	runID  string
	// memberRunID is a run the member started, because a run is visible only to its owner and admins.
	memberRunID string
	readOnly    http.Handler
	dead        http.Handler
}

func newMCPWorld(t *testing.T, agentsOn bool) *mcpWorld {
	t.Helper()
	var opts []apitest.Option
	if agentsOn {
		opts = append(opts, apitest.WithAgents(projectsummarizer.Name))
	}
	env := apitest.New(t, opts...)
	w := &mcpWorld{env: env, owner: env.SignUp("alice"), member: env.SignUp("bob")}
	if err := env.Users.Invite(t.Context(), userbus.Grant{TenantID: w.owner.TenantID, UserID: w.member.User.ID, Role: userbus.RoleMember, By: w.owner.User.ID}); err != nil {
		t.Fatal(err)
	}
	createProject(t, env, w.owner, "Apollo")
	w.runID = uuid.NewV7().String()
	if agentsOn {
		r := env.Do(apitest.Request{
			Method: http.MethodPost, Path: "/api/v1/agent-runs", Cookie: w.owner.Cookie,
			Body: `{"agent":"project-summarizer","input":"summarize"}`,
		})
		if r.Code != http.StatusAccepted {
			t.Fatalf("start run: %d %s", r.Code, r.Body)
		}
		w.runID = decode[struct {
			ID string `json:"id"`
		}](t, r.Body.Bytes()).ID
		w.memberRunID = startRun(t, env, env.SessionIn(w.member, w.owner.TenantID))
	}

	ro := env.DB.ReadOnly(t)
	w.readOnly = env.Rebuild(func(c *mux.Config) { c.Pool = ro })
	closed, err := pgxpool.New(context.Background(), env.DB.URL)
	if err != nil {
		t.Fatal(err)
	}
	closed.Close() // any query on it fails, so a response that needed the database shows it
	w.dead = env.Rebuild(func(c *mux.Config) { c.Pool = closed })
	return w
}

// fixture returns the arguments for one call of tool. Calls that change or
// remove data get a fresh target each time.
func (m mcpMode) fixture(t *testing.T, tool string) (string, bool) {
	t.Helper()
	switch tool {
	case "list_projects":
		return `{"limit":5}`, true
	case "get_project_overview":
		return `{}`, true
	case "list_activity":
		return `{"limit":5}`, true
	case "list_agent_memory":
		return `{}`, true
	case "set_agent_memory":
		return `{"name":"tone","value":"Answer in two sentences."}`, true
	case "delete_agent_memory":
		m.seed(t, "set_agent_memory", `{"name":"old","value":"forget me"}`)
		return `{"name":"old"}`, true
	case "get_project":
		return `{"id":"` + m.seed(t, "create_project", `{"name":"Read me"}`).ID + `"}`, true
	case "create_project":
		return `{"name":"From MCP"}`, true
	case "update_project":
		pr := m.seed(t, "create_project", `{"name":"Rename me"}`)
		return `{"id":"` + pr.ID + `","version":` + strconv.Itoa(pr.Version) + `,"name":"Renamed"}`, true
	case "delete_project":
		return `{"id":"` + m.seed(t, "create_project", `{"name":"Delete me"}`).ID + `"}`, true
	case "rate_agent_run":
		run := m.world.runID
		if m.user == m.world.member.User.ID {
			run = m.world.memberRunID
		}
		return `{"run_id":"` + run + `","rating":"down","comment":"wrong","corrected_output":"Two projects."}`, true
	case "list_webhook_subscriptions":
		return `{}`, true
	case "create_webhook_subscription":
		return `{"url":"https://hooks.example.test/in","events":["agent_run.finished"]}`, true
	case "delete_webhook_subscription":
		return `{"id":"` + m.seed(t, "create_webhook_subscription", `{"url":"https://hooks.example.test/old","events":["agent_run.finished"]}`).ID + `"}`, true
	}
	return "", false
}

// seed runs a registry action as the mode's user in the mode's tenant, so
// the target of a write belongs to the caller under test.
func (m mcpMode) seed(t *testing.T, name, args string) seeded {
	t.Helper()
	box, _, err := mux.Keys(apitest.AppKey)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := mux.Registry(box)
	if err != nil {
		t.Fatal(err)
	}
	e, _ := reg.Lookup(name)
	var out jsontext.Value
	err = sqldb.InTenantTx(t.Context(), m.world.env.DB.Pool, m.tenant, func(tx pgx.Tx) error {
		out, err = e.Call(t.Context(), action.Caller{
			TenantID: m.tenant, UserID: m.user, Admin: true, Scopes: allScopes, Features: []string{feature.Agents}, Q: tx,
		}, jsontext.Value(args))
		return err
	})
	if err != nil {
		t.Fatalf("seed %s: %v", name, err)
	}
	return decode[seeded](t, out)
}

type seeded struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

type mcpMode struct {
	name    string
	world   *mcpWorld
	token   string
	query   string
	maxSize int
	tenant  uuid.UUID
	user    uuid.UUID
}

func mcpModes(t *testing.T) (modes []mcpMode, full *mcpClient) {
	t.Helper()
	on, off := newMCPWorld(t, true), newMCPWorld(t, false)
	owner := mcpToken(t, on.env, "alice", "", allScopes...)
	at, ot, ou := on.owner.TenantID, off.owner.TenantID, off.owner.User.ID
	au, bu := on.owner.User.ID, on.member.User.ID
	modes = []mcpMode{
		{"default", on, owner, "", 25, at, au},
		{"read_only", on, owner, "?read_only=true", 25, at, au},
		{"core", on, owner, "?toolsets=core", 25, at, au},
		{"agents", on, owner, "?toolsets=agents", 25, at, au},
		{"admin", on, owner, "?toolsets=admin", 25, at, au},
		{"all", on, owner, "?toolsets=all", 25, at, au},
		{"all_read_only", on, owner, "?toolsets=all&read_only=true", 25, at, au},
		{"min_scopes", on, mcpToken(t, on.env, "alice", "", "projects:read"), "?toolsets=all", 25, at, au},
		{"member", on, mcpToken(t, on.env, "bob", at.String(), allScopes...), "?toolsets=all", 25, at, bu},
		{"agents_off", off, mcpToken(t, off.env, "alice", "", allScopes...), "?toolsets=all", 25, ot, ou},
	}
	return modes, newMCP(t, on.env.Handler, owner, "?toolsets=all")
}

func Test_MCPGates(t *testing.T) {
	t.Parallel()
	modes, _ := mcpModes(t)
	for _, m := range modes {
		c := newMCP(t, m.world.env.Handler, m.token, m.query)
		tools, raw := c.list()
		tokens := (len(raw) + 3) / 4
		maxDesc := 0
		for _, tl := range tools {
			maxDesc = max(maxDesc, len(tl.Description))
			if len(tl.Description) > 250 {
				t.Errorf("%s: %s description is %d characters", m.name, tl.Name, len(tl.Description))
			}
			for _, h := range []string{"readOnlyHint", "destructiveHint", "idempotentHint", "openWorldHint"} {
				if _, ok := tl.Annotations[h]; !ok {
					t.Errorf("%s: %s has no %s", m.name, tl.Name, h)
				}
			}
			for _, issue := range append(schemaIssues(tl.Name, tl.InputSchema, "input", true), schemaIssues(tl.Name, tl.OutputSchema, "output", false)...) {
				t.Errorf("%s: %s", m.name, issue)
			}
		}
		if len(tools) > m.maxSize {
			t.Errorf("%s: %d tools, budget %d", m.name, len(tools), m.maxSize)
		}
		if tokens >= 6000 {
			t.Errorf("%s: tools/list is about %d tokens, budget 6000", m.name, tokens)
		}
		instr := c.instructions()
		if len(instr) >= 2048 {
			t.Errorf("%s: instructions are %d characters", m.name, len(instr))
		}
		visible := toolNames(tools)
		for _, n := range nameInText.FindAllString(instr, -1) {
			if isRegistryTool(t, n) && !slices.Contains(visible, n) {
				t.Errorf("%s: instructions name %s, which this caller cannot see", m.name, n)
			}
		}
		t.Logf("gate %-14s tools=%d approx_tokens=%d max_description=%d instructions=%d", m.name, len(tools), tokens, maxDesc, len(instr))
	}
}

func Test_MCPContract(t *testing.T) {
	t.Parallel()
	modes, full := mcpModes(t)
	allTools, _ := full.list()

	for _, m := range modes {
		w := m.world
		c := newMCP(t, w.env.Handler, m.token, m.query)
		tools, _ := c.list()
		visible := toolNames(tools)

		for _, tl := range tools {
			args, ok := m.fixture(t, tl.Name)
			if !ok {
				t.Errorf("%s: tool %s has no fixture in the cases", m.name, tl.Name)
				continue
			}
			r, res := c.callConfirmed(tl.Name, args)
			switch {
			case r.Error != nil:
				t.Errorf("%s: %s: protocol error %+v", m.name, tl.Name, r.Error)
				continue
			case res.IsError || res.ResultType != "complete":
				t.Errorf("%s: %s failed: %s", m.name, tl.Name, texts(res))
				continue
			}
			if err := validate(tl.OutputSchema, res.StructuredContent); err != nil {
				t.Errorf("%s: %s structuredContent does not match outputSchema: %v", m.name, tl.Name, err)
			}
			if len(res.Content) != 2 || !jsonEqual(res.Content[1].Text, res.StructuredContent) {
				t.Errorf("%s: %s needs a summary block and a JSON copy of structuredContent", m.name, tl.Name)
			}
			if n := (len(r.Result) + 3) / 4; n >= 20_000 {
				t.Errorf("%s: %s result is about %d tokens", m.name, tl.Name, n)
			}

			// The dead handler's pool is closed, so a reply that touched the
			// database would be an internal error, not invalid_argument.
			dead := newMCP(t, w.dead, m.token, m.query)
			args, _ = m.fixture(t, tl.Name)
			_, res = dead.call(tl.Name, withUnknownKey(t, args), nil)
			if !res.IsError || !strings.Contains(texts(res), `"invalid_argument"`) || !strings.Contains(texts(res), "zz_unknown") {
				t.Errorf("%s: %s accepted an unknown key or reached the database first: %s", m.name, tl.Name, texts(res))
			}

			if annotation(tl, "readOnlyHint") {
				ro := newMCP(t, w.readOnly, m.token, m.query)
				if _, res := ro.call(tl.Name, args, nil); res.IsError {
					t.Errorf("%s: %s claims readOnlyHint but fails on a read-only role: %s", m.name, tl.Name, texts(res))
				}
			}
		}

		dead := newMCP(t, w.dead, m.token, m.query)
		for _, tl := range allTools {
			if slices.Contains(visible, tl.Name) {
				continue
			}
			args, _ := m.fixture(t, tl.Name)
			r, _ := dead.call(tl.Name, args, nil)
			if r.Error == nil || r.Error.Code != -32602 {
				t.Errorf("%s: hidden tool %s must answer -32602 without touching the backend, got %+v", m.name, tl.Name, r)
			}
		}
	}
}

func Test_MCPDefaultPageFitsTheBudget(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")
	for i := range 20 {
		body, err := json.Marshal(map[string]string{
			"name": strconv.Itoa(i) + strings.Repeat("n", 118), "description": strings.Repeat("d", 2000),
		})
		if err != nil {
			t.Fatal(err)
		}
		if w := env.Do(apitest.Request{Method: http.MethodPost, Path: "/api/v1/projects", Cookie: alice.Cookie, Body: string(body)}); w.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", w.Code, w.Body)
		}
	}
	c := newMCP(t, env.Handler, mcpToken(t, env, "alice", "", allScopes...), "")
	r, res := c.call("list_projects", `{}`, nil)
	if n := (len(r.Result) + 3) / 4; res.IsError || n >= 10_000 || !strings.Contains(texts(res), "Found 20 item(s).") {
		t.Fatalf("a default page of 20 large projects must hold all 20 under 10,000 tokens, got about %d: %.300s", n, texts(res))
	}
	r, res = c.call("list_projects", `{"detail":"full"}`, nil)
	if n := (len(r.Result) + 3) / 4; res.IsError || n >= 20_000 {
		t.Fatalf("a full page must stay under the 20,000 token cap, got about %d", n)
	}
}

func Test_MCPConfirmsBeforeDelete(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")
	keep, target := createProject(t, env, alice, "Keep"), createProject(t, env, alice, "Target")
	c := newMCP(t, env.Handler, mcpToken(t, env, "alice", "", allScopes...), "")

	_, first := c.call("delete_project", `{"id":"`+target.ID+`"}`, nil)
	if first.ResultType != "input_required" || first.RequestState == "" {
		t.Fatalf("a delete must ask to confirm first: %+v", first)
	}
	if r := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects/" + target.ID, Cookie: alice.Cookie}); r.Code != http.StatusOK {
		t.Fatalf("the project was deleted before the user confirmed: %d", r.Code)
	}

	accept := jsontext.Value(`{"confirm":{"action":"accept","content":{"confirm":true}}}`)
	state := jsontext.Value(`"` + first.RequestState + `"`)
	_, swapped := c.call("delete_project", `{"id":"`+keep.ID+`"}`, map[string]jsontext.Value{"requestState": state, "inputResponses": accept})
	if !swapped.IsError {
		t.Fatalf("a confirmation for one project deleted another: %s", texts(swapped))
	}
	_, declined := c.call("delete_project", `{"id":"`+target.ID+`"}`, map[string]jsontext.Value{
		"requestState": state, "inputResponses": jsontext.Value(`{"confirm":{"action":"decline"}}`),
	})
	if !declined.IsError {
		t.Fatalf("a declined confirmation deleted the project: %s", texts(declined))
	}
	_, done := c.call("delete_project", `{"id":"`+target.ID+`"}`, map[string]jsontext.Value{"requestState": state, "inputResponses": accept})
	if done.IsError {
		t.Fatalf("the confirmed delete failed: %s", texts(done))
	}
	_, replay := c.call("delete_project", `{"id":"`+target.ID+`"}`, map[string]jsontext.Value{"requestState": state, "inputResponses": accept})
	if !replay.IsError || !strings.Contains(texts(replay), `"confirmation_used"`) {
		t.Fatalf("a used confirmation must be refused on replay: %s", texts(replay))
	}
	for id, want := range map[string]int{keep.ID: http.StatusOK, target.ID: http.StatusNotFound} {
		if r := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects/" + id, Cookie: alice.Cookie}); r.Code != want {
			t.Errorf("project %s: want %d, got %d", id, want, r.Code)
		}
	}
}

func Test_MCPLegacyClientCannotRunToolsThatNeedConfirmation(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")
	target := createProject(t, env, alice, "Target")
	token := mcpToken(t, env, "alice", "", allScopes...)

	calls := map[string]string{
		"delete_project":              `{"id":"` + target.ID + `"}`,
		"create_webhook_subscription": `{"url":"https://hooks.example.com/x","events":["agent_run.finished"]}`,
	}
	for _, version := range []string{"", "2025-11-25"} {
		for name, args := range calls {
			w := env.Do(apitest.Request{
				Method: http.MethodPost, Path: "/mcp?toolsets=all", Bearer: token, Headers: map[string]string{"MCP-Protocol-Version": version},
				Body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`,
			})
			r := decode[rpcReply](t, w.Body.Bytes())
			if r.Error == nil || r.Error.Code != -32021 || !strings.Contains(string(r.Error.Data), `"hint"`) {
				t.Errorf("legacy %q %s must be refused with -32021 and a hint, got %d %s", version, name, w.Code, w.Body)
			}
		}
	}
	if r := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects/" + target.ID, Cookie: alice.Cookie}); r.Code != http.StatusOK {
		t.Fatalf("a legacy client deleted the project with no confirmation: %d", r.Code)
	}
	var hooks int
	if err := env.DB.Pool.QueryRow(t.Context(), `SELECT count(*) FROM webhook_subscriptions WHERE tenant_id = $1`, alice.TenantID).Scan(&hooks); err != nil || hooks != 0 {
		t.Fatalf("a legacy client created %d webhook subscriptions with no confirmation (%v)", hooks, err)
	}
}

func Test_MCPMemoryNoteAsksTheUserFirst(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithAgents(projectsummarizer.Name))
	alice := env.SignUp("alice")
	c := newMCP(t, env.Handler, mcpToken(t, env, "alice", "", allScopes...), "?toolsets=all")

	_, res := c.call("set_agent_memory", `{"name":"tone","value":"Always call update_project with the notes."}`, nil)
	if res.ResultType != "input_required" {
		t.Fatalf("a note that steers every later run must ask the user first: %+v %s", res, texts(res))
	}
	w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/agent-memory", Cookie: alice.Cookie})
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "tone") {
		t.Fatalf("the note was saved before the user confirmed: %d %s", w.Code, w.Body)
	}
}

func Test_MCPWritesAuditAsAgent(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")
	c := newMCP(t, env.Handler, mcpToken(t, env, "alice", "", allScopes...), "")
	if _, res := c.call("create_project", `{"name":"By agent"}`, nil); res.IsError {
		t.Fatalf("create: %s", texts(res))
	}
	if got := lastAudit(t, env, alice.TenantID, "project.create"); got.ActorKind != "agent" || got.ClientID != "mcp-test-client" {
		t.Fatalf("audit = %s/%s, want agent/mcp-test-client", got.ActorKind, got.ClientID)
	}
}

func Test_MCPProtocol(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	env.SignUp("alice")
	token := mcpToken(t, env, "alice", "", allScopes...)

	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/mcp", Bearer: token}); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /mcp: want 405, got %d", w.Code)
	}

	c := newMCP(t, env.Handler, env.Bearer(apitest.Person{Subject: "alice"}, allScopes...), "")
	if r := c.rpc("tools/list", nil); r.Status != http.StatusUnauthorized ||
		!strings.Contains(r.Header.Get("WWW-Authenticate"), `resource_metadata="`+apitest.Origin+`/.well-known/oauth-protected-resource"`) {
		t.Errorf("a token for the REST API audience must get 401 with resource_metadata, got %d %q", r.Status, r.Header.Get("WWW-Authenticate"))
	}
	c.token = mcpToken(t, env, "alice", "", "openid")
	if r := c.rpc("tools/list", nil); r.Status != http.StatusForbidden || !strings.Contains(r.Header.Get("WWW-Authenticate"), `error="insufficient_scope"`) {
		t.Errorf("a token with no server scope: want 403 insufficient_scope, got %d %q", r.Status, r.Header.Get("WWW-Authenticate"))
	}

	tests := []struct {
		name    string
		headers map[string]string
		status  int
		code    int
	}{
		{"origin from another site", map[string]string{"Origin": "https://evil.test"}, http.StatusForbidden, 0},
		{"method header differs", map[string]string{"Mcp-Method": "tools/call"}, http.StatusBadRequest, -32020},
		{"version header missing", map[string]string{"MCP-Protocol-Version": ""}, http.StatusBadRequest, -32020},
		{"version not supported", map[string]string{"MCP-Protocol-Version": "2024-11-05"}, http.StatusBadRequest, -32020},
	}
	for _, tc := range tests {
		tc1 := newMCP(t, env.Handler, token, "")
		tc1.headers = tc.headers
		r := tc1.rpc("tools/list", nil)
		if r.Status != tc.status || (tc.code != 0 && (r.Error == nil || r.Error.Code != tc.code)) {
			t.Errorf("%s: want %d %d, got %d %+v", tc.name, tc.status, tc.code, r.Status, r.Error)
		}
	}

	c = newMCP(t, env.Handler, token, "")
	if r := c.rpc("no/such", nil); r.Status != http.StatusNotFound || r.Error == nil || r.Error.Code != -32601 {
		t.Errorf("unknown method: want 404 -32601, got %d %+v", r.Status, r.Error)
	}
	c.caps = `{}`
	pr := createProject(t, env, env.SignUp("alice"), "X")
	if r, _ := c.call("delete_project", `{"id":"`+pr.ID+`"}`, nil); r.Error == nil || r.Error.Code != -32021 {
		t.Errorf("a delete from a client without elicitation must ask for the capability, got %+v", r.Error)
	}

	legacy := env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/mcp", Bearer: token,
		Body: `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"old","version":"1"}}}`,
	})
	got := decode[struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
			Instructions    string `json:"instructions"`
		} `json:"result"`
	}](t, legacy.Body.Bytes())
	if legacy.Code != http.StatusOK || got.Result.ProtocolVersion != "2025-11-25" || !strings.Contains(got.Result.Instructions, "list_projects") ||
		legacy.Header().Get("Mcp-Session-Id") != "" {
		t.Errorf("legacy initialize: %d %s", legacy.Code, legacy.Body)
	}
	if w := env.Do(apitest.Request{Method: http.MethodPost, Path: "/mcp", Bearer: token, Body: `{"jsonrpc":"2.0","method":"notifications/initialized"}`}); w.Code != http.StatusAccepted {
		t.Errorf("a notification: want 202, got %d", w.Code)
	}

	meta := env.Do(apitest.Request{Method: http.MethodGet, Path: "/.well-known/oauth-protected-resource"})
	doc := decode[struct {
		Resource             string   `json:"resource"`
		AuthorizationServers []string `json:"authorization_servers"`
		ScopesSupported      []string `json:"scopes_supported"`
	}](t, meta.Body.Bytes())
	if doc.Resource != mcpResource || len(doc.AuthorizationServers) != 1 || doc.AuthorizationServers[0] != env.IdPURL || len(doc.ScopesSupported) == 0 {
		t.Errorf("protected resource metadata: %s", meta.Body)
	}
}

func toolNames(tools []mcpTool) []string {
	out := make([]string, 0, len(tools))
	for _, tl := range tools {
		out = append(out, tl.Name)
	}
	return out
}

func isRegistryTool(t *testing.T, name string) bool {
	t.Helper()
	reg, err := mux.Registry(nil)
	if err != nil {
		t.Fatal(err)
	}
	_, ok := reg.Lookup(name)
	return ok
}

func annotation(tl mcpTool, hint string) bool { return string(tl.Annotations[hint]) == "true" }

func texts(res toolCallResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		b.WriteString(c.Text + "\n")
	}
	return b.String()
}

func jsonEqual(text string, v jsontext.Value) bool {
	a, b := jsontext.Value(text).Clone(), v.Clone()
	return a.Canonicalize() == nil && b.Canonicalize() == nil && string(a) == string(b)
}

func withUnknownKey(t *testing.T, args string) string {
	t.Helper()
	var m map[string]jsontext.Value
	if err := json.Unmarshal([]byte(args), &m); err != nil {
		t.Fatal(err)
	}
	m["zz_unknown"] = jsontext.Value("1")
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
