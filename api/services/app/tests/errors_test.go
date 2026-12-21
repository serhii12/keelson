package tests

import (
	"net/http"
	"strings"
	"testing"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/foundation/web"
)

func Test_ServerErrorsAreGeneric(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")

	if _, err := env.DB.Owner.Exec(t.Context(), `ALTER TABLE projects RENAME TO projects_gone`); err != nil {
		t.Fatal(err)
	}

	w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects", Cookie: alice.Cookie})
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("want 500, got %d %s", w.Code, w.Body)
	}

	want := `{"type":"about:blank","title":"Internal Server Error","status":500,"code":"internal",` +
		`"hint":"Retry later. If it fails again, give trace_id to support.","trace_id":""}`
	if got := stripTrace(w.Body.String()); got != want {
		t.Fatalf("500 body must be generic:\n got %s\nwant %s", got, want)
	}

	traceID := decode[web.Problem](t, w.Body.Bytes()).TraceID
	logs := env.Logs()
	if traceID == "" || !strings.Contains(logs, traceID) || !strings.Contains(logs, "projects") {
		t.Fatal("the log must hold the real error under the response's trace ID")
	}
}

func Test_UnavailableBodiesAreGeneric(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")

	w := env.Do(apitest.Request{Method: http.MethodPost, Path: "/api/v1/agent-runs", Cookie: alice.Cookie, Body: `{"agent":"x","input":"y"}`})
	want := `{"type":"about:blank","title":"Service Unavailable","status":503,"code":"unavailable",` +
		`"hint":"Ask the operator to turn this feature on.","trace_id":""}`
	if got := stripTrace(w.Body.String()); w.Code != http.StatusServiceUnavailable || got != want {
		t.Errorf("a turned-off feature must get the generic 503 body:\n got %d %s\nwant %s", w.Code, got, want)
	}
	if decode[web.Problem](t, w.Body.Bytes()).TraceID == "" {
		t.Error("the turned-off feature 503 has no trace_id")
	}

	env.State.SetDraining()
	w = env.Do(apitest.Request{Method: http.MethodGet, Path: "/up"})
	p := decode[web.Problem](t, w.Body.Bytes())
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Content-Type") != web.ProblemContentType || p.TraceID == "" || p.Detail != "" {
		t.Errorf("/up while draining must be a problem body with a trace_id and no detail: %d %s", w.Code, w.Body)
	}
}
