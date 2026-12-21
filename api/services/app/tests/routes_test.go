package tests

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/foundation/web"
)

func Test_RoutesRequireCredentials(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)

	for _, rt := range env.App.Routes() {
		if rt.Access == "" {
			t.Errorf("%s has no access label", rt.Pattern())
			continue
		}
		if strings.HasPrefix(rt.Access, "public") || rt.Method == "" {
			continue
		}

		path := strings.ReplaceAll(rt.Path, "{id}", "01945a3c-0000-7000-8000-000000000000")
		body := ""
		if rt.Method == http.MethodPost || rt.Method == http.MethodPatch || rt.Method == http.MethodPut {
			body = `{}`
		}
		w := env.Do(apitest.Request{Method: rt.Method, Path: path, Body: body})
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s without credentials: want 401, got %d", rt.Pattern(), w.Code)
		}
		if w.Header().Get("WWW-Authenticate") == "" {
			t.Errorf("%s: 401 without WWW-Authenticate", rt.Pattern())
		}
	}
}

func Test_UnknownPaths(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)

	tests := []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/api/v1/nope", http.StatusNotFound},
		{http.MethodGet, "/api/v2/projects", http.StatusNotFound},
		{http.MethodPost, "/api/v1/projects/01945a3c-0000-7000-8000-000000000000/archive", http.StatusNotFound},
		{http.MethodGet, "/debug/pprof/", http.StatusNotFound},
		{http.MethodGet, "/auth/unknown", http.StatusNotFound},
		{http.MethodPost, "/some/client/route", http.StatusMethodNotAllowed},
	}
	for _, tt := range tests {
		w := env.Do(apitest.Request{Method: tt.method, Path: tt.path})
		if w.Code != tt.want {
			t.Errorf("%s %s: want %d, got %d", tt.method, tt.path, tt.want, w.Code)
		}
		if ct := w.Header().Get("Content-Type"); ct != "application/problem+json" {
			t.Errorf("%s %s: want problem+json, got %q", tt.method, tt.path, ct)
		}
	}

	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/projects/123"}); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "root") {
		t.Errorf("client routes must load the app shell, got %d", w.Code)
	}
	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/assets/missing.js"}); w.Code != http.StatusNotFound {
		t.Errorf("a missing asset must be 404, not the app shell, got %d", w.Code)
	}
}

func Test_WrongMethodOnAnAPIPathIs405(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithAgents("project-summarizer"))
	for _, tc := range []struct{ method, path, allow string }{
		{http.MethodPut, "/api/v1/projects", "GET, HEAD, POST"},
		{http.MethodPost, "/api/v1/projects/01945a3c-0000-7000-8000-000000000000", "GET, HEAD, PATCH, DELETE"},
		{http.MethodDelete, "/api/v1/agent-runs", "GET, HEAD, POST"},
	} {
		w := env.Do(apitest.Request{Method: tc.method, Path: tc.path})
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != tc.allow {
			t.Errorf("%s %s: got %d Allow %q, want 405 Allow %q", tc.method, tc.path, w.Code, w.Header().Get("Allow"), tc.allow)
		}
	}
	if w := env.Do(apitest.Request{Method: http.MethodPut, Path: "/api/v1/nope"}); w.Code != http.StatusNotFound {
		t.Errorf("an unknown API path: want 404, got %d", w.Code)
	}
}

func Test_RouteWithoutAccessDenies(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")

	var unset auth.Access
	if unset.Label() != "" {
		t.Fatalf("a route with no Access is labeled %q; the route test skips public routes, so it must be empty", unset.Label())
	}
	authn := auth.New(slog.New(slog.DiscardHandler), env.Users, env.Sessions, auth.Config{})
	env.App.Handle(web.Route{Method: http.MethodGet, Path: "/api/v1/unset-access", Access: unset.Label()},
		func(context.Context, *http.Request) web.Encoder { return web.JSON{Value: "secret"} },
		mid.Authenticate(authn, unset))
	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/unset-access", Cookie: alice.Cookie}); w.Code != http.StatusUnauthorized {
		t.Fatalf("a route with no Access let a session through: %d %s", w.Code, w.Body)
	}
}
