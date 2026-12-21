package tests

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/app/sdk/mux"
	"github.com/serhii12/keelson/business/domain/agentbus/agents"
	"github.com/serhii12/keelson/business/domain/agentbus/agents/projectsummarizer"
	"github.com/serhii12/keelson/business/domain/agentbus/runner"
	"github.com/serhii12/keelson/business/sdk/agent"
)

func Test_RunEventsResumeAndStayInTenant(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithAgents(projectsummarizer.Name))
	alice, bob := env.SignUp("alice"), env.SignUp("bob")
	p := createProject(t, env, alice, "Apollo")

	w := env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/agent-runs", Cookie: alice.Cookie,
		Body: `{"agent":"project-summarizer","input":"rename Apollo"}`,
	})
	runID := decode[struct {
		ID string `json:"id"`
	}](t, w.Body.Bytes()).ID
	reg, err := mux.Registry(nil)
	if err != nil {
		t.Fatal(err)
	}
	drain(t, env, runner.New(runner.Config{
		Pool: env.DB.Pool, Model: &renamer{id: p.ID, version: p.Version}, Agents: agents.All(), Actions: reg,
		Caps: agent.Caps{MaxTurns: 4, MaxToolCallsPerTurn: 4, MaxOutputTokens: 100, ToolTimeout: 5 * time.Second},
	}))

	path := "/api/v1/agent-runs/" + runID + "/events"
	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: path, Cookie: bob.Cookie}); w.Code != http.StatusNotFound {
		t.Fatalf("another tenant's run stream: want 404, got %d", w.Code)
	}

	full := env.Do(apitest.Request{Method: http.MethodGet, Path: path, Cookie: alice.Cookie})
	if ct := full.Header().Get("Content-Type"); full.Code != http.StatusOK || ct != "text/event-stream" {
		t.Fatalf("stream: %d %q", full.Code, ct)
	}
	for _, want := range []string{
		"id: 1\nevent: step.started", "id: 2\nevent: tool.called", `"tool":"update_project","arguments":{"id":`,
		`"tool":"update_project","status":"SUCCESS"`, "event: run.finished", `"usage":{"input_tokens"`,
	} {
		if !strings.Contains(full.Body.String(), want) {
			t.Errorf("the stream lacks %q:\n%s", want, full.Body)
		}
	}
	if !strings.HasPrefix(full.Body.String(), "event: run.snapshot\n") || !strings.Contains(full.Body.String(), `"last_seq":4`) {
		t.Errorf("a stream must open with run.snapshot and the last sequence number:\n%s", full.Body)
	}

	resumed := env.Do(apitest.Request{Method: http.MethodGet, Path: path, Cookie: alice.Cookie, Headers: map[string]string{"Last-Event-ID": "2"}})
	body := resumed.Body.String()
	if strings.Contains(body, "id: 1\n") || strings.Contains(body, "id: 2\n") || !strings.Contains(body, "id: 3\n") || !strings.Contains(body, "event: run.finished") {
		t.Fatalf("a resumed stream must start after Last-Event-ID 2:\n%s", body)
	}
}

func Test_RunEventsEndWhenTheSessionEnds(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithAgents(projectsummarizer.Name))
	alice := env.SignUp("alice")
	w := env.Do(apitest.Request{Method: http.MethodPost, Path: "/api/v1/agent-runs", Cookie: alice.Cookie, Body: `{"agent":"project-summarizer","input":"wait"}`})
	runID := decode[struct {
		ID string `json:"id"`
	}](t, w.Body.Bytes()).ID

	// The run stays queued, so only the logout can end the stream early.
	logout := time.AfterFunc(300*time.Millisecond, func() {
		if err := env.Sessions.Revoke(context.Background(), alice.Cookie); err != nil {
			t.Error(err)
		}
	})
	defer logout.Stop()
	start := time.Now()
	stream := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/agent-runs/" + runID + "/events", Cookie: alice.Cookie, Timeout: 20 * time.Second})
	if took := time.Since(start); stream.Code != http.StatusOK || took > 10*time.Second {
		t.Fatalf("a stream must end within a poll of the logout: status %d after %v", stream.Code, took)
	}
}
