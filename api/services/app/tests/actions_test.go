package tests

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/app/sdk/mux"
	"github.com/serhii12/keelson/business/domain/agentbus/agents"
	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/business/types/scope"
)

// writesWithoutAction are write routes that no agent or client tool may run.
var writesWithoutAction = map[string]string{
	"POST /api/v1/agent-runs":                "starts the agent loop itself; a tool must not start agents",
	"POST /api/v1/agent-runs/{id}/approvals": "only a person decides; an agent must never approve",
	"POST /api/v1/agent-runs/{id}/cancel":    "run control stays with the person who watches the run",
	"PUT /api/v1/me/tenant":                  "switches the browser session's tenant; a token has a fixed tenant",
	"POST /auth/logout":                      "ends the browser session; only the person in the browser logs out",
	"POST /hooks/demo":                       "an inbound webhook that a provider signs; no caller of ours sends it",
	"POST /mcp":                              "the MCP door itself; each tools/call runs a registry action",
}

func Test_ActionParity(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	reg, err := mux.Registry(nil)
	if err != nil {
		t.Fatal(err)
	}

	routed := map[string]bool{}
	for _, rt := range env.App.Routes() {
		key := rt.Method + " " + rt.Path
		if rt.Action != "" {
			e, ok := reg.Lookup(rt.Action)
			switch {
			case !ok:
				t.Errorf("route %s runs %q, which is not in the registry", key, rt.Action)
			case !e.Info.Serves(action.HTTP):
				t.Errorf("route %s runs %s, which says it has no HTTP door", key, rt.Action)
			}
			routed[rt.Action] = true
			continue
		}
		write := rt.Method == http.MethodPost || rt.Method == http.MethodPut || rt.Method == http.MethodPatch || rt.Method == http.MethodDelete
		if _, exempt := writesWithoutAction[key]; write && !exempt {
			t.Errorf("write route %s has no action; define it in the registry first", key)
		}
	}
	checkRoutesRunTheirAction(t, env)

	for _, e := range reg.All() {
		if !routed[e.Info.Name] && e.Info.Serves(action.HTTP) {
			t.Errorf("action %s has no HTTP route; add one, or leave the HTTP door out with a reason", e.Info.Name)
		}
	}

	for name, def := range agents.All() {
		for _, tool := range def.Tools {
			if _, ok := reg.Lookup(tool); !ok {
				t.Errorf("agent %s lists tool %q, which is not a registry action", name, tool)
			}
		}
	}
}

// checkRoutesRunTheirAction calls every route with an action label and
// reads the canonical log line, so a route labeled with one action that
// runs another, or runs none, fails.
func checkRoutesRunTheirAction(t *testing.T, env *apitest.Env) {
	t.Helper()
	alice := env.SignUp("alice")
	want := map[string]string{}
	for _, rt := range env.App.Routes() {
		if rt.Action == "" {
			continue
		}
		key := rt.Method + " " + rt.Path
		want[key] = rt.Action
		path := strings.NewReplacer("{id}", "01945a3c-0000-7000-8000-000000000000", "{name}", "probe").Replace(rt.Path)
		env.Do(apitest.Request{Method: rt.Method, Path: path, Cookie: alice.Cookie, Body: "{}"})
	}
	ran := map[string]string{}
	for line := range strings.Lines(env.Logs()) {
		var l struct {
			Route  string `json:"http.route"`
			Action string `json:"app.action"`
		}
		if json.Unmarshal([]byte(line), &l, jsontext.AllowDuplicateNames(true)) == nil && l.Route != "" {
			ran[l.Route] = l.Action
		}
	}
	for key, name := range want {
		if ran[key] != name {
			t.Errorf("route %s is labeled %s but ran %q", key, name, ran[key])
		}
	}
}

// spy is a Querier that counts calls and fails them, so a test can prove
// that no query ran.
type spy struct{ calls atomic.Int32 }

var errSpy = errors.New("spy: no backend call expected")

func (s *spy) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) { //antislop:allow anyparam the Querier port mirrors pgx
	s.calls.Add(1)
	return pgconn.CommandTag{}, errSpy
}

func (s *spy) Query(context.Context, string, ...any) (pgx.Rows, error) { //antislop:allow anyparam the Querier port mirrors pgx
	s.calls.Add(1)
	return nil, errSpy
}

func (s *spy) QueryRow(context.Context, string, ...any) pgx.Row { //antislop:allow anyparam the Querier port mirrors pgx
	s.calls.Add(1)
	return nil
}

func Test_UnknownArgumentsFailBeforeBackend(t *testing.T) {
	t.Parallel()
	reg, err := mux.Registry(nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range reg.All() {
		t.Run(e.Info.Name, func(t *testing.T) {
			t.Parallel()
			db := &spy{}
			c := action.Caller{
				TenantID: uuid.NewV7(), UserID: uuid.NewV7(), Admin: true,
				Scopes: []string{scope.ProjectsRead, scope.ProjectsWrite, scope.AgentsRun}, Q: db,
				IdempotencyKey: "run:call",
			}
			_, err := e.Call(t.Context(), c, jsontext.Value(`{"zz_unknown":1}`))

			ae, ok := errors.AsType[*action.Error](err)
			if !ok || ae.Code != action.InvalidArgument || len(ae.Fields) != 1 || ae.Fields[0].Field != "zz_unknown" {
				t.Fatalf("want invalid_argument naming zz_unknown, got %v", err)
			}
			if !strings.Contains(ae.Message, "Allowed arguments") && !strings.Contains(ae.Message, "takes no arguments") {
				t.Errorf("the message must list the allowed arguments: %q", ae.Message)
			}
			if n := db.calls.Load(); n != 0 {
				t.Fatalf("the backend got %d calls before the unknown key was rejected", n)
			}
		})
	}
}
