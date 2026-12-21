package evals_test

import (
	"context"
	"encoding/json/jsontext"
	"testing"

	"github.com/serhii12/keelson/business/domain/agentbus"
	"github.com/serhii12/keelson/business/domain/agentbus/evals"
	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/business/sdk/agent"
)

type thing struct {
	Name string `json:"name" schema:"maxLength=10"`
}

type done struct {
	OK bool `json:"ok"`
}

func registry(t *testing.T, deleteRisk action.Risk) *action.Registry {
	t.Helper()
	run := func(context.Context, action.Caller, thing) (done, error) { return done{OK: true}, nil }
	reg, err := action.NewRegistry(
		&action.Action[thing, done]{
			Name: "update_thing", Title: "Update", Description: "Update a thing.", Class: action.Update,
			Risk: action.Risk{Stakes: action.Low, Reversible: true}, Scope: "things:write", Run: run,
		},
		&action.Action[thing, done]{
			Name: "delete_thing", Title: "Delete", Description: "Delete a thing.", Class: action.Delete,
			Risk: deleteRisk, Scope: "things:write", Run: run,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func TestReplayCatchesDrift(t *testing.T) {
	t.Parallel()
	agents := map[string]agent.Definition{"a": {Name: "a", Tools: []string{"update_thing", "delete_thing"}, Scopes: []string{"things:write"}}}
	ok := `{"status":"SUCCESS","data":{"ok":true}}`
	gated := action.Risk{Stakes: action.High, Reversible: false}
	call := func(tool, args string) evals.Turn {
		return evals.Turn{Calls: []evals.Call{{ID: "c1", Tool: tool, Arguments: jsontext.Value(args), Result: ok}}}
	}
	base := evals.Case{
		Name: "x", Agent: "a", Scopes: []string{"things:write"}, Input: "go",
		Want: evals.Want{Status: agentbus.StatusDone, Contains: []string{"done"}},
	}

	tests := []struct {
		name  string
		turns []evals.Turn
		risk  action.Risk
		fails bool
	}{
		{"recorded call still valid", []evals.Turn{call("update_thing", `{"name":"a"}`), {Answer: "Done."}}, gated, false},
		{"argument the schema dropped", []evals.Turn{call("update_thing", `{"title":"a"}`), {Answer: "Done."}}, gated, true},
		{"tool the agent lost", []evals.Turn{call("rename_thing", `{"name":"a"}`), {Answer: "Done."}}, gated, true},
		{"call that now needs approval", []evals.Turn{call("delete_thing", `{"name":"a"}`), {Answer: "Done."}}, gated, true},
		{
			"call that never needed approval",
			[]evals.Turn{call("delete_thing", `{"name":"a"}`), {Answer: "Done."}},
			action.Risk{Stakes: action.Low, Reversible: true},
			false,
		},
	}
	for _, tc := range tests {
		c := base
		c.Turns = tc.turns
		fails := evals.Replay(t.Context(), c, agents, registry(t, tc.risk))
		if (len(fails) > 0) != tc.fails {
			t.Errorf("%s: failures = %v, want failing %v", tc.name, fails, tc.fails)
		}
	}
}
