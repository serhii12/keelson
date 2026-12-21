package tests

import (
	"net/http"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/foundation/web"
)

func Test_RootSpanCarriesTenant(t *testing.T) {
	t.Parallel()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	env := apitest.New(t, apitest.WithTracer(tp.Tracer("test")))
	alice := env.SignUp("alice")

	w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects", Cookie: alice.Cookie})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body)
	}

	want := map[string]string{
		"http.route":    "GET /api/v1/projects",
		"app.tenant_id": alice.TenantID.String(),
		"app.user_id":   alice.User.ID.String(),
	}
	var roots int
	for _, s := range rec.Ended() {
		if s.SpanKind() != trace.SpanKindServer {
			continue
		}
		roots++
		got := map[string]string{}
		for _, a := range s.Attributes() {
			got[string(a.Key)] = a.Value.String()
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("root span %s = %q, want %q", k, got[k], v)
			}
		}
	}
	if roots != 1 {
		t.Fatalf("root spans = %d, want 1", roots)
	}
}

func Test_EveryRequestIsObserved(t *testing.T) {
	t.Parallel()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	env := apitest.New(t, apitest.WithTracer(tp.Tracer("test")))
	alice := env.SignUp("alice")

	for _, tc := range []struct {
		name string
		req  apitest.Request
		code int
	}{
		{"health", apitest.Request{Method: http.MethodGet, Path: "/up"}, http.StatusOK},
		{"liveness", apitest.Request{Method: http.MethodGet, Path: "/livez"}, http.StatusOK},
		{"spa", apitest.Request{Method: http.MethodGet, Path: "/projects"}, http.StatusOK},
		{"api-catch-all", apitest.Request{Method: http.MethodGet, Path: "/api/v1/nope"}, http.StatusNotFound},
		{"router-405", apitest.Request{Method: http.MethodPost, Path: "/projects"}, http.StatusMethodNotAllowed},
		{"mcp-get", apitest.Request{Method: http.MethodGet, Path: "/mcp"}, http.StatusMethodNotAllowed},
		{"body-413", apitest.Request{Method: http.MethodPost, Path: "/api/v1/projects", Body: `"` + strings.Repeat("x", 70_000) + `"`}, http.StatusRequestEntityTooLarge},
		{"cross-origin-403", apitest.Request{
			Method: http.MethodPost, Path: "/api/v1/projects", Cookie: alice.Cookie, Body: `{"name":"x"}`,
			Headers: map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.test"},
		}, http.StatusForbidden},
		{"cors-preflight", apitest.Request{
			Method: http.MethodOptions, Path: "/api/v1/projects",
			Headers: map[string]string{"Origin": "https://evil.test", "Access-Control-Request-Method": http.MethodPost},
		}, http.StatusNoContent},
	} {
		spans, lines := len(rec.Ended()), strings.Count(env.Logs(), "canonical-log-line")
		w := env.Do(tc.req)
		if w.Code != tc.code {
			t.Errorf("%s: status %d, want %d", tc.name, w.Code, tc.code)
			continue
		}
		ended := rec.Ended()[spans:]
		if len(ended) != 1 || ended[0].SpanKind() != trace.SpanKindServer {
			t.Errorf("%s: %d new spans, want one root server span", tc.name, len(ended))
			continue
		}
		if got := strings.Count(env.Logs(), "canonical-log-line") - lines; got != 1 {
			t.Errorf("%s: %d canonical log lines, want 1", tc.name, got)
		}
		if w.Header().Get("Content-Type") == web.ProblemContentType {
			if got := decode[web.Problem](t, w.Body.Bytes()).TraceID; got != ended[0].SpanContext().TraceID().String() {
				t.Errorf("%s: problem trace_id %q is not the root span's trace", tc.name, got)
			}
		}
	}
}

func Test_ErrorsReachTheSpanWithoutDetail(t *testing.T) {
	t.Parallel()
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec))
	env := apitest.New(t, apitest.WithTracer(tp.Tracer("test")))
	alice := env.SignUp("alice")
	if _, err := env.DB.Owner.Exec(t.Context(), `ALTER TABLE projects RENAME TO projects_gone`); err != nil {
		t.Fatal(err)
	}

	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects", Cookie: alice.Cookie}); w.Code != http.StatusInternalServerError {
		t.Fatalf("want 500, got %d", w.Code)
	}
	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects?limit=0", Cookie: alice.Cookie}); w.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d", w.Code)
	}

	var got []map[string]string
	for _, s := range rec.Ended() {
		if s.SpanKind() != trace.SpanKindServer {
			continue
		}
		for _, ev := range s.Events() {
			if ev.Name != "exception" {
				continue
			}
			m := map[string]string{}
			for _, a := range ev.Attributes {
				m[string(a.Key)] = a.Value.String()
			}
			got = append(got, m)
		}
	}
	if len(got) != 2 || got[0]["app.error.code"] != "internal" || got[1]["app.error.code"] != "invalid_argument" {
		t.Fatalf("exception events = %v, want one for the 500 and one for the 400", got)
	}
	if !strings.Contains(got[0]["exception.type"], "PgError") {
		t.Errorf("the 500 event names no cause type: %v", got[0])
	}
	for k, v := range got[0] {
		if strings.Contains(v, "projects") || strings.Contains(v, "does not exist") {
			t.Errorf("the 500 event %s holds the cause text: %q", k, v)
		}
	}
}
