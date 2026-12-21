package tests

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/business/domain/agentbus/agents/projectsummarizer"
)

type problem struct {
	Status int    `json:"status"`
	Detail string `json:"detail"`
	Errors []struct {
		Field   string `json:"field"`
		Message string `json:"message"`
	} `json:"errors"`
}

func Test_StrictInput(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")

	tests := []struct {
		name   string
		body   string
		ctype  string
		status int
		fields []string
	}{
		{"create-400-unknown-fields", `{"name":"x","owner_id":"y","tenant_id":"z"}`, "", 400, []string{"owner_id", "tenant_id"}},
		{"create-400-every-field", `{"name":"","description":"` + strings.Repeat("d", 2001) + `"}`, "", 400, []string{"description", "name"}},
		{"create-400-duplicate-key", `{"name":"a","name":"b"}`, "", 400, []string{""}},
		{"create-400-invalid-utf8", "{\"name\":\"\xff\"}", "", 400, []string{""}},
		{"create-400-wrong-type", `{"name":42}`, "", 400, []string{"name"}},
		{"create-400-unknown-and-wrong-type", `{"name":42,"tenant_id":"x"}`, "", 400, []string{"name", "tenant_id"}},
		{"create-400-unknown-and-invalid", `{"name":"","owner_id":"y"}`, "", 400, []string{"name", "owner_id"}},
		{"create-400-trailing-data", `{"name":"a"} {"name":"b"}`, "", 400, []string{""}},
		{"create-415", `{"name":"a"}`, "text/plain", 415, nil},
		{"create-400-control-chars", `{"name":"a\u0000b"}`, "", 400, []string{"name"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := apitest.Request{Method: http.MethodPost, Path: "/api/v1/projects", Cookie: alice.Cookie, Body: tt.body}
			if tt.ctype != "" {
				r.Headers = map[string]string{"Content-Type": tt.ctype}
			}
			w := env.Do(r)
			if w.Code != tt.status {
				t.Fatalf("want %d, got %d %s", tt.status, w.Code, w.Body)
			}
			if tt.fields == nil {
				return
			}
			p := decode[problem](t, w.Body.Bytes())
			got := make([]string, 0, len(p.Errors))
			for _, e := range p.Errors {
				got = append(got, e.Field)
			}
			if strings.Join(got, ",") != strings.Join(tt.fields, ",") {
				t.Fatalf("fields: want %v, got %v (%s)", tt.fields, got, w.Body)
			}
		})
	}

	t.Run("query-400", func(t *testing.T) {
		t.Parallel()
		for _, q := range []string{"limit=101", "limit=0", "sort=password_hash", "cursor=%%%", "tenant_id=x", "limit=1&limit=100", "sort=name&sort=-name"} {
			if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects?" + q, Cookie: alice.Cookie}); w.Code != http.StatusBadRequest {
				t.Errorf("?%s: want 400, got %d", q, w.Code)
			}
		}
	})
}

func Test_BodyCap413(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")

	big := `{"name":"x","description":"` + strings.Repeat("a", 70<<10) + `"}`
	w := env.Do(apitest.Request{Method: http.MethodPost, Path: "/api/v1/projects", Cookie: alice.Cookie, Body: big})
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("want 413, got %d", w.Code)
	}
}

func Test_BuiltCursorIsABadRequest(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithAgents(projectsummarizer.Name))
	alice := env.SignUp("alice")
	createProject(t, env, alice, "Apollo")

	const marker = "not-a-time'; select pg_sleep(5)--"
	cursor := func(id, v string) string {
		return base64.RawURLEncoding.EncodeToString([]byte(`{"id":"` + id + `","v":"` + v + `"}`))
	}
	built := cursor("01945a3c-0000-7000-8000-000000000000", marker)
	for _, path := range []string{
		"/api/v1/projects?cursor=" + built,
		"/api/v1/projects?sort=-created_at&cursor=" + built,
		"/api/v1/agent-runs?cursor=" + built,
		"/api/v1/activity?cursor=" + built,
		"/api/v1/webhook-subscriptions?cursor=" + built,
		"/api/v1/projects?sort=name&cursor=" + cursor("not-a-uuid", "Apollo"),
	} {
		if w := env.Do(apitest.Request{Method: http.MethodGet, Path: path, Cookie: alice.Cookie}); w.Code != http.StatusBadRequest {
			t.Errorf("GET %s: want 400, got %d %s", path, w.Code, w.Body)
		}
	}
	if strings.Contains(env.Logs(), "pg_sleep") {
		t.Error("the cursor value reached the logs")
	}
	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects?sort=name&cursor=" + built, Cookie: alice.Cookie}); w.Code != http.StatusOK {
		t.Errorf("a name cursor holds any text: want 200, got %d %s", w.Code, w.Body)
	}
}
