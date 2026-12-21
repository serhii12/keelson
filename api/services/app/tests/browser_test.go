package tests

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/app/sdk/auth"
)

func Test_CORS(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithCORS("https://partner.test"))

	preflight := func(origin string) *httptest.ResponseRecorder {
		return env.Do(apitest.Request{Method: http.MethodOptions, Path: "/api/v1/projects", Headers: map[string]string{
			"Origin": origin, "Access-Control-Request-Method": "POST",
		}})
	}

	if w := preflight("https://partner.test"); w.Header().Get("Access-Control-Allow-Origin") != "https://partner.test" {
		t.Fatalf("listed origin must be allowed: %v", w.Header())
	}
	for _, o := range []string{"null", "https://partner.test.evil.test", "http://partner.test"} {
		w := preflight(o)
		if got := w.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("origin %q must not be allowed, got ACAO %q", o, got)
		}
		if !strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "Origin") {
			t.Errorf("origin %q: missing Vary: Origin", o)
		}
	}
}

func Test_SecurityHeadersAndCSRF(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")

	for _, path := range []string{"/api/v1/projects", "/", "/api/v1/missing"} {
		w := env.Do(apitest.Request{Method: http.MethodGet, Path: path, Cookie: alice.Cookie})
		h := w.Header()
		if h.Get("X-Content-Type-Options") != "nosniff" ||
			!strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") ||
			!strings.HasPrefix(h.Get("Strict-Transport-Security"), "max-age=") {
			t.Errorf("%s: missing security headers: %v", path, h)
		}
		if strings.HasPrefix(path, "/api/") && h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: API responses must be no-store", path)
		}
	}

	w := env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/projects", Cookie: alice.Cookie, Body: `{"name":"csrf"}`,
		Headers: map[string]string{"Sec-Fetch-Site": "cross-site"},
	})
	if w.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST: want 403, got %d", w.Code)
	}

	// Old browsers send no Fetch Metadata, so the custom header is the only defense there.
	w = env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/projects", Cookie: alice.Cookie, Body: `{"name":"x"}`,
		Headers: map[string]string{auth.CSRFHeader: ""},
	})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("session POST without %s: want 401, got %d", auth.CSRFHeader, w.Code)
	}
}

func Test_SignInFlow(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)

	w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/auth/login?return_to=/projects"})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("login: %d", w.Code)
	}
	authURL, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	q := authURL.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("nonce") == "" || q.Get("state") == "" {
		t.Fatalf("authorization request must use PKCE S256, state and nonce: %s", authURL)
	}

	binding := cookieFrom(t, w, "__Host-keelson_login")
	if !binding.Secure || !binding.HttpOnly || binding.SameSite != http.SameSiteLaxMode || binding.Path != "/" || binding.Domain != "" {
		t.Fatalf("binding cookie flags: %+v", binding)
	}

	form := maps.Clone(q)
	form.Set("sub", "carol")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, env.IdPURL+"/authorize", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if err = resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	callback, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}

	w = env.Do(apitest.Request{Method: http.MethodGet, Path: callback.RequestURI()})
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/signin?error") {
		t.Fatalf("callback without binding cookie must fail: %d %s", w.Code, w.Header().Get("Location"))
	}

	req = httptest.NewRequestWithContext(t.Context(), http.MethodGet, apitest.Origin+callback.RequestURI(), nil)
	req.AddCookie(binding)
	w = httptest.NewRecorder()
	env.Handler.ServeHTTP(w, req)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/projects" {
		t.Fatalf("callback: %d %s", w.Code, w.Header().Get("Location"))
	}

	session := cookieFrom(t, w, auth.SessionCookie)
	if !strings.HasPrefix(session.Name, "__Host-") || !session.Secure || !session.HttpOnly ||
		session.SameSite != http.SameSiteStrictMode || session.Path != "/" || session.Domain != "" {
		t.Fatalf("session cookie flags: %+v", session)
	}

	w = env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/me", Cookie: session.Value})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "carol@example.test") {
		t.Fatalf("me: %d %s", w.Code, w.Body)
	}

	req = httptest.NewRequestWithContext(t.Context(), http.MethodGet, apitest.Origin+callback.RequestURI(), nil)
	req.AddCookie(binding)
	w = httptest.NewRecorder()
	env.Handler.ServeHTTP(w, req)
	if !strings.HasPrefix(w.Header().Get("Location"), "/signin?error") {
		t.Fatal("a replayed callback must fail")
	}

	w = env.Do(apitest.Request{Method: http.MethodPost, Path: "/auth/logout", Cookie: session.Value})
	if w.Code != http.StatusNoContent {
		t.Fatalf("logout: %d", w.Code)
	}
	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/me", Cookie: session.Value}); w.Code != http.StatusUnauthorized {
		t.Fatalf("after logout: want 401, got %d", w.Code)
	}
}

func Test_OpenRedirect(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	for _, rt := range []string{"//evil.test", `/\evil.test`, "https://evil.test"} {
		w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/auth/login?return_to=" + url.QueryEscape(rt)})
		if w.Code != http.StatusSeeOther {
			t.Fatalf("%q: %d", rt, w.Code)
		}
		var stored string
		err := env.DB.Pool.QueryRow(t.Context(), `SELECT return_to FROM login_states ORDER BY created_at DESC LIMIT 1`).Scan(&stored)
		if err != nil || stored != "/" {
			t.Errorf("return_to %q stored as %q, want /", rt, stored)
		}
	}
}

func cookieFrom(t *testing.T, w *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if c.Name == name && c.MaxAge >= 0 && c.Value != "" {
			return c
		}
	}
	t.Fatalf("cookie %s not set; got %v", name, w.Result().Cookies())
	return nil
}

func Test_ResponseHeadersAreSentOnce(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")

	w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects"})
	if got := w.Header().Values("Cache-Control"); w.Code != http.StatusUnauthorized || len(got) != 1 || got[0] != "no-store" {
		t.Errorf("401 Cache-Control = %q, want one no-store", got)
	}
	w = env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/me", Cookie: alice.Cookie})
	if got := w.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Errorf("JSON Content-Type = %q, want the utf-8 charset", got)
	}
}
