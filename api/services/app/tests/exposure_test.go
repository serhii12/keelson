package tests

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/serhii12/keelson/app/sdk/apitest"
)

func Test_Health(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)

	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/up"}); w.Code != http.StatusOK || w.Body.String() != "ok" {
		t.Fatalf("/up: got %d %q", w.Code, w.Body)
	}

	env.State.SetDraining()
	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/up"}); w.Code != http.StatusServiceUnavailable {
		t.Errorf("/up while draining: want 503, got %d", w.Code)
	}
}

func Test_UnreachableIssuerFailsOnlySignIn(t *testing.T) {
	t.Parallel()
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	env := apitest.New(t, apitest.WithIssuer(dead.URL))
	alice := env.SignUp("alice")

	for _, path := range []string{"/up", "/version.json"} {
		if w := env.Do(apitest.Request{Method: http.MethodGet, Path: path}); w.Code != http.StatusOK {
			t.Errorf("%s: want 200, got %d", path, w.Code)
		}
	}
	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/me", Cookie: alice.Cookie}); w.Code != http.StatusOK {
		t.Errorf("session request: want 200, got %d", w.Code)
	}
	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/auth/login"}); w.Code != http.StatusServiceUnavailable {
		t.Errorf("/auth/login: want 503, got %d %s", w.Code, w.Body)
	}
	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/me", Bearer: env.Bearer(alice)}); w.Code != http.StatusUnauthorized {
		t.Errorf("bearer request: want 401, got %d", w.Code)
	}
}

func Test_DockerignoreIsAllowlist(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../../.dockerignore")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(data))
	if len(lines) == 0 || lines[0] != "*" {
		t.Fatal(".dockerignore must start with * and list what the build may see, so .env, .git and keys never reach the image")
	}
	for _, l := range lines[1:] {
		for _, banned := range []string{".env", ".git", ".kamal", "secrets"} {
			if strings.Contains(l, banned) && strings.HasPrefix(l, "!") {
				t.Errorf(".dockerignore allows %s", l)
			}
		}
	}
}

func Test_LogsHoldNoSecrets(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")
	bearer := env.Bearer(alice, "projects:read", "projects:write")

	env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects", Bearer: bearer})
	env.Do(apitest.Request{Method: http.MethodPost, Path: "/api/v1/projects", Cookie: alice.Cookie, Body: `{"name":"secret-project-name-7731"}`})
	env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects", Bearer: bearer + "x"})
	env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects?q=" + url.QueryEscape("query-value-5521"), Cookie: alice.Cookie})
	env.Do(apitest.Request{Method: http.MethodGet, Path: "/auth/callback?code=code-value-9931&state=state-value-1193"})

	logs := env.Logs()
	for name, value := range map[string]string{
		"bearer token":  bearer,
		"session token": alice.Cookie,
		"client secret": apitest.ClientSecret,
		"sql bind":      "secret-project-name-7731",
		"query string":  "query-value-5521",
		"oauth code":    "code-value-9931",
		"oauth state":   "state-value-1193",
	} {
		if strings.Contains(logs, value) {
			t.Errorf("%s leaked into the logs", name)
		}
	}

	var failures int
	if err := env.DB.Admin(t).QueryRow(t.Context(),
		`SELECT count(*) FROM audit_events WHERE action = 'auth.login' AND outcome = 'failure'`).Scan(&failures); err != nil {
		t.Fatal(err)
	}
	if failures == 0 {
		t.Error("a failed sign-in must write an audit event")
	}
}
