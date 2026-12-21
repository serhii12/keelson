package tests

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/business/domain/agentbus/agents/projectsummarizer"
	"github.com/serhii12/keelson/business/domain/userbus"
)

type activityPage struct {
	Items []struct {
		ActorKind string `json:"actor_kind"`
		Action    string `json:"action"`
		Target    string `json:"target"`
	} `json:"items"`
}

func Test_ActivityShowsEachPersonTheirOwnEvents(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithAgents(projectsummarizer.Name))
	alice, bob, carol := env.SignUp("alice"), env.SignUp("bob"), env.SignUp("carol")
	if err := env.Users.Invite(t.Context(), userbus.Grant{TenantID: alice.TenantID, UserID: bob.User.ID, Role: userbus.RoleMember, By: alice.User.ID}); err != nil {
		t.Fatal(err)
	}
	bob.Cookie = env.SessionIn(bob, alice.TenantID)

	mine := createProject(t, env, alice, "Alice's")
	createProject(t, env, bob, "Bob's")
	run := startRun(t, env, alice.Cookie)
	if w := env.Do(apitest.Request{Method: http.MethodPost, Path: "/api/v1/agent-runs/" + run + "/cancel", Cookie: alice.Cookie}); w.Code != http.StatusOK {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	c := newMCP(t, env.Handler, mcpToken(t, env, "alice", "", allScopes...), "")
	if _, res := c.call("create_project", `{"name":"By agent"}`, nil); res.IsError {
		t.Fatalf("create: %s", texts(res))
	}

	list := func(cookie, query string) activityPage {
		t.Helper()
		w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/activity" + query, Cookie: cookie})
		if w.Code != http.StatusOK {
			t.Fatalf("activity: %d %s", w.Code, w.Body)
		}
		return decode[activityPage](t, w.Body.Bytes())
	}

	owner := list(alice.Cookie, "")
	seen := map[string]int{}
	for _, it := range owner.Items {
		seen[it.Action]++
		if it.Action == "agent.cancel" && it.Target != run {
			t.Errorf("the cancel row names %q, want the run %s", it.Target, run)
		}
		if it.Action == "project.create" && it.ActorKind == "human" && it.Target == "" {
			t.Errorf("a project.create row has no target")
		}
	}
	if seen["project.create"] != 3 || seen["agent.cancel"] != 1 {
		t.Errorf("the admin sees %v, want 3 project.create (theirs, the member's, the agent's) and 1 agent.cancel", seen)
	}

	agentOnly := list(alice.Cookie, "?actor_kind=agent")
	if len(agentOnly.Items) != 1 || agentOnly.Items[0].ActorKind != "agent" {
		t.Errorf("actor_kind=agent returned %+v", agentOnly.Items)
	}

	member := list(bob.Cookie, "")
	if len(member.Items) != 1 || member.Items[0].Target == mine.ID {
		t.Errorf("a member must see only their own event, got %+v", member.Items)
	}
	if other := list(carol.Cookie, ""); strings.Contains(stringify(other), mine.ID) || strings.Contains(stringify(other), run) {
		t.Errorf("another tenant saw this tenant's activity: %+v", other.Items)
	}
}

func stringify(p activityPage) string {
	var b strings.Builder
	for _, it := range p.Items {
		b.WriteString(it.Action + " " + it.Target + "\n")
	}
	return b.String()
}

func Test_AgentMemoryIsPrivateAndCapped(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithAgents(projectsummarizer.Name))
	alice, bob := env.SignUp("alice"), env.SignUp("bob")
	if err := env.Users.Invite(t.Context(), userbus.Grant{TenantID: alice.TenantID, UserID: bob.User.ID, Role: userbus.RoleAdmin, By: alice.User.ID}); err != nil {
		t.Fatal(err)
	}
	bobCookie := env.SessionIn(bob, alice.TenantID)

	put := func(cookie, name string) int {
		t.Helper()
		return env.Do(apitest.Request{Method: http.MethodPut, Path: "/api/v1/agent-memory/" + name, Cookie: cookie, Body: `{"value":"Answer briefly."}`}).Code
	}
	if code := put(alice.Cookie, "tone"); code != http.StatusOK {
		t.Fatalf("save: %d", code)
	}
	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/agent-memory", Cookie: bobCookie}); w.Body.String() != `{"items":[],"has_more":false}` {
		t.Errorf("a tenant admin read another person's notes: %s", w.Body)
	}
	if w := env.Do(apitest.Request{Method: http.MethodDelete, Path: "/api/v1/agent-memory/tone", Cookie: bobCookie}); w.Code != http.StatusNotFound {
		t.Errorf("a tenant admin deleted another person's note: %d", w.Code)
	}

	for i := range 49 {
		if code := put(alice.Cookie, "note-"+strconv.Itoa(i)); code != http.StatusOK {
			t.Fatalf("save note %d: %d", i, code)
		}
	}
	if code := put(alice.Cookie, "one-too-many"); code != http.StatusConflict {
		t.Errorf("note 51 must be refused with 409, got %d", code)
	}
	if code := put(alice.Cookie, "tone"); code != http.StatusOK {
		t.Errorf("replacing a note at the cap must work, got %d", code)
	}
}

func Test_AgentRunContextIsBounded(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithAgents(projectsummarizer.Name))
	alice := env.SignUp("alice")
	ids := make([]string, 21)
	for i := range ids {
		ids[i] = `"01945a3c-0000-7000-8000-0000000000` + strconv.Itoa(10+i) + `"`
	}
	for _, tc := range []struct {
		name    string
		context string
		want    int
	}{
		{"valid", `{"view":"project","q":"Apollo","selected_ids":[` + ids[0] + `]}`, http.StatusAccepted},
		{"too-many-ids", `{"view":"projects","selected_ids":[` + strings.Join(ids, ",") + `]}`, http.StatusBadRequest},
		{"not-an-id", `{"view":"projects","selected_ids":["../admin"]}`, http.StatusBadRequest},
		{"unknown-view", `{"view":"billing"}`, http.StatusBadRequest},
		{"unknown-key", `{"view":"projects","role":"admin"}`, http.StatusBadRequest},
	} {
		w := env.Do(apitest.Request{
			Method: http.MethodPost, Path: "/api/v1/agent-runs", Cookie: alice.Cookie,
			Body: `{"agent":"project-summarizer","input":"look","context":` + tc.context + `}`,
		})
		if w.Code != tc.want {
			t.Errorf("%s: want %d, got %d %s", tc.name, tc.want, w.Code, w.Body)
		}
	}
}
