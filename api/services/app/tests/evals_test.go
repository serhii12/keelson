package tests

import (
	"context"
	"log/slog"
	"net/http"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/app/sdk/mux"
	"github.com/serhii12/keelson/business/domain/agentbus"
	"github.com/serhii12/keelson/business/domain/agentbus/agents"
	"github.com/serhii12/keelson/business/domain/agentbus/agents/projectsummarizer"
	"github.com/serhii12/keelson/business/domain/agentbus/evals"
	"github.com/serhii12/keelson/business/domain/agentbus/runner"
	"github.com/serhii12/keelson/business/domain/agentbus/stores/agentdb"
	"github.com/serhii12/keelson/business/sdk/agent"
	"github.com/serhii12/keelson/business/sdk/jobs"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/foundation/llm"
)

func Test_Evals(t *testing.T) {
	t.Parallel()
	set, err := evals.Set()
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[evals.Kind]int{}
	reg, err := mux.Registry(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range set {
		kinds[c.Kind]++
		for _, f := range evals.Replay(t.Context(), c, agents.All(), reg) {
			t.Errorf("%s (%s): %s", c.Name, c.Kind, f)
		}
	}
	if kinds[evals.Capability] < 3 || kinds[evals.Regression] < 2 {
		t.Errorf("the eval set needs at least 3 capability and 2 regression cases, has %v", kinds)
	}
}

// wrongRename skips get_project, so update_project fails without a
// version, and then claims success anyway.
type wrongRename struct{ calls int }

func (m *wrongRename) Chat(context.Context, llm.Request) (llm.Response, error) {
	m.calls++
	msg := llm.Message{Role: llm.RoleAssistant}
	switch m.calls {
	case 1:
		msg.ToolCalls = []llm.ToolCall{{ID: "call-1", Name: "list_projects", Arguments: `{"q":"Apollo","limit":5}`}}
	case 2:
		msg.ToolCalls = []llm.ToolCall{{ID: "call-2", Name: "update_project", Arguments: `{"id":"01945a3c-0000-7000-8000-000000000001","name":"Apollo 2"}`}}
	default:
		msg.Content = "Renamed Apollo to Apollo 2."
	}
	return llm.Response{Message: msg}, nil
}

func Test_FeedbackBecomesRegressionCase(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithAgents(projectsummarizer.Name))
	alice := env.SignUp("alice")
	createProject(t, env, alice, "Apollo")

	w := env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/agent-runs", Cookie: alice.Cookie,
		Body: `{"agent":"project-summarizer","input":"Rename Apollo to Apollo 2."}`,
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
	drain(t, env, runner.New(runner.Config{
		Pool: env.DB.Pool, Model: &wrongRename{}, Agents: agents.All(), Actions: reg,
		Caps: agent.Caps{MaxTurns: 4, MaxToolCallsPerTurn: 4, MaxOutputTokens: 100, ToolTimeout: 5 * time.Second},
	}))

	const correction = "I could not rename Apollo: update_project needs the current version from get_project."
	w = env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/agent-runs/" + runID + "/feedback", Cookie: alice.Cookie,
		Body: `{"rating":"down","comment":"it did not rename","corrected_output":"` + correction + `"}`,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("feedback: %d %s", w.Code, w.Body)
	}
	if got := lastAudit(t, env, alice.TenantID, "agent.feedback"); got.ActorKind != "human" {
		t.Errorf("feedback audit actor = %s", got.ActorKind)
	}

	var run agentbus.Run
	var msgs []agentbus.Message
	var fb []agentbus.Feedback
	err = sqldb.InTenantTx(t.Context(), env.DB.Pool, alice.TenantID, func(tx pgx.Tx) error {
		b := agentbus.New(agentdb.New(tx))
		id := uuid.MustParse(runID)
		var qerr error
		if run, qerr = b.QueryByID(t.Context(), alice.TenantID, id, agentbus.Viewer{UserID: alice.User.ID}); qerr != nil {
			return qerr
		}
		if msgs, qerr = b.Messages(t.Context(), alice.TenantID, id); qerr != nil {
			return qerr
		}
		fb, qerr = b.Feedback(t.Context(), alice.TenantID, id)
		return qerr
	})
	if err != nil || len(fb) != 1 {
		t.Fatalf("load run: %v, feedback %d", err, len(fb))
	}

	c, err := evals.FromRun("regression-rename-needs-version", run, msgs, fb[0])
	if err != nil {
		t.Fatal(err)
	}
	if fails := evals.Replay(t.Context(), c, agents.All(), reg); len(fails) > 0 {
		t.Fatalf("a regression case made from feedback does not replay: %v", fails)
	}
	if c.Want.Contains[0] != correction || c.Want.NotContains[0] != "Renamed Apollo to Apollo 2." {
		t.Fatalf("the case must expect the correction and reject the rated answer: %+v", c.Want)
	}
}

func Test_FeatureOffActionsRefuse(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")
	w := env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/agent-runs/" + uuid.NewV7().String() + "/feedback",
		Cookie: alice.Cookie, Body: `{"rating":"up"}`,
	})
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("an action whose feature is off must refuse on HTTP too: %d %s", w.Code, w.Body)
	}
}

func drain(t *testing.T, env *apitest.Env, turns *runner.Runner) {
	t.Helper()
	queue := jobs.New(env.DB.Pool, slog.New(slog.DiscardHandler), true)
	queue.Handle(agentbus.TurnJob, turns.Handle)
	for range 20 {
		found, err := queue.RunOne(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !found {
			return
		}
	}
}
