package tests

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/serhii12/keelson/api"
	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/foundation/mcpclient"
	"github.com/serhii12/keelson/foundation/web"
)

func Test_MCPDryRunRunsNothing(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")
	target := createProject(t, env, alice, "Target")
	srv := httptest.NewServer(env.Handler)
	t.Cleanup(srv.Close)
	client := mcpclient.Client{URL: srv.URL + "/mcp", Token: mcpToken(t, env, "alice", "", allScopes...), HTTP: srv.Client()}
	dry := mcpclient.CallOptions{DryRun: true}

	out, err := client.Call(t.Context(), "delete_project", jsontext.Value(`{"id":"`+target.ID+`"}`), dry)
	var got struct {
		DryRun            bool `json:"dry_run"`
		NeedsConfirmation bool `json:"needs_confirmation"`
	}
	if err != nil || json.Unmarshal(out, &got) != nil || !got.DryRun || !got.NeedsConfirmation {
		t.Fatalf("dry run of a delete = %s %v, want dry_run and needs_confirmation", out, err)
	}
	if r := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects/" + target.ID, Cookie: alice.Cookie}); r.Code != http.StatusOK {
		t.Fatalf("a dry run deleted the project: %d", r.Code)
	}

	_, err = client.Call(t.Context(), "delete_project", jsontext.Value(`{"id":"`+target.ID+`","force":true}`), dry)
	if te, ok := mcpclient.AsToolError(err); !ok || te.Code != "invalid_argument" {
		t.Fatalf("a dry run must still refuse unknown arguments: %v", err)
	}
	reader := mcpclient.Client{URL: client.URL, Token: mcpToken(t, env, "alice", "", "projects:read"), HTTP: srv.Client()}
	if _, err := reader.Call(t.Context(), "create_project", jsontext.Value(`{"name":"No"}`), dry); err == nil {
		t.Fatal("a dry run must still check the scope")
	}
	list := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects", Cookie: alice.Cookie}).Body.String()
	if strings.Contains(list, `"No"`) {
		t.Fatal("a dry run created a project")
	}
}

func Test_CLICallConfirmsOnlyWithYes(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")
	target := createProject(t, env, alice, "Target")
	srv := httptest.NewServer(env.Handler)
	t.Cleanup(srv.Close)
	client := mcpclient.Client{URL: srv.URL + "/mcp", Token: mcpToken(t, env, "alice", "", allScopes...), HTTP: srv.Client()}
	args := jsontext.Value(`{"id":"` + target.ID + `"}`)

	_, err := client.Call(t.Context(), "delete_project", args, mcpclient.CallOptions{})
	if te, ok := mcpclient.AsToolError(err); !ok || te.Code != mcpclient.ConfirmationRequired || te.Hint == "" {
		t.Fatalf("a delete without --yes = %v, want %s with a hint", err, mcpclient.ConfirmationRequired)
	}
	if r := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects/" + target.ID, Cookie: alice.Cookie}); r.Code != http.StatusOK {
		t.Fatalf("the project was deleted without --yes: %d", r.Code)
	}

	if _, err = client.Call(t.Context(), "delete_project", args, mcpclient.CallOptions{Confirm: true}); err != nil {
		t.Fatalf("a delete with --yes: %v", err)
	}
	if r := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects/" + target.ID, Cookie: alice.Cookie}); r.Code != http.StatusNotFound {
		t.Fatalf("the confirmed delete left the project: %d", r.Code)
	}

	_, err = client.Call(t.Context(), "get_project", args, mcpclient.CallOptions{})
	if te, ok := mcpclient.AsToolError(err); !ok || te.Code != "not_found" {
		t.Fatalf("a tool error must keep its code: %v", err)
	}
	bad := mcpclient.Client{URL: client.URL, Token: "not-a-token", HTTP: srv.Client()}
	_, err = bad.Tools(t.Context(), "")
	if te, ok := mcpclient.AsToolError(err); !ok || te.Code != "unauthenticated" {
		t.Fatalf("a bad token = %v, want the problem code unauthenticated", err)
	}
}

var mdLink = regexp.MustCompile(`\]\(([^)]+)\)`)

func Test_LLMsTxt(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithOpenAPI(api.OpenAPI))

	r := env.Do(apitest.Request{Method: http.MethodGet, Path: "/llms.txt"})
	body := r.Body.String()
	if r.Code != http.StatusOK || !strings.HasPrefix(body, "# ") || !strings.Contains(body, "\n> ") {
		t.Fatalf("/llms.txt = %d, want an H1 then a blockquote summary:\n%s", r.Code, body)
	}
	actions := env.Do(apitest.Request{Method: http.MethodGet, Path: "/actions.md"}).Body.String()

	links := mdLink.FindAllStringSubmatch(body, -1)
	if len(links) < 5 {
		t.Fatalf("/llms.txt has %d links", len(links))
	}
	for _, m := range links {
		target, anchor, _ := strings.Cut(m[1], "#")
		if strings.Contains(target, "://") {
			continue
		}
		// The MCP endpoint takes POST only, so GET proves it exists with 405.
		if got := env.Do(apitest.Request{Method: http.MethodGet, Path: "/" + target}).Code; got == http.StatusNotFound {
			t.Errorf("dead link %s", m[1])
		}
		if anchor != "" && !strings.Contains(actions, "\n## "+anchor+"\n") {
			t.Errorf("link %s names no section of actions.md", m[1])
		}
	}

	for _, name := range []string{"list_projects", "delete_project", "create_webhook_subscription"} {
		if !strings.Contains(body, "["+name+"]") {
			t.Errorf("/llms.txt does not list %s", name)
		}
	}
	if spec := env.Do(apitest.Request{Method: http.MethodGet, Path: "/openapi.json"}); spec.Code != http.StatusOK || spec.Body.String() != string(api.OpenAPI) {
		t.Errorf("/openapi.json must serve the embedded contract, got %d", spec.Code)
	}
	if link := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/me"}).Header().Get("Link"); link != `</llms.txt>; rel="describedby"` {
		t.Errorf("API responses must carry the describedby link, got %q", link)
	}
}

func Test_RepoLLMsTxtLinksResolve(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cerr := root.Close(); cerr != nil {
			t.Error(cerr)
		}
	})
	data, err := root.ReadFile("llms.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "# ") {
		t.Fatal("llms.txt must start with an H1")
	}
	for _, m := range mdLink.FindAllStringSubmatch(string(data), -1) {
		target, _, _ := strings.Cut(m[1], "#")
		if strings.Contains(target, "://") || target == "" {
			continue
		}
		if _, err := root.Stat(target); err != nil {
			t.Errorf("dead link %s in llms.txt", m[1])
		}
	}
}

func Test_BackendOnlyUnknownPathsAreProblems(t *testing.T) {
	t.Parallel()
	env := apitest.New(t, apitest.WithoutWebApp())
	if slices.ContainsFunc(env.App.Routes(), func(r web.Route) bool { return r.Path == "/" }) {
		t.Fatal("a backend-only app registered the web app route")
	}
	for _, p := range []string{"/", "/projects", "/assets/app.js", "/index.html"} {
		r := env.Do(apitest.Request{Method: http.MethodGet, Path: p})
		if r.Code != http.StatusNotFound || !strings.HasPrefix(r.Header().Get("Content-Type"), "application/problem+json") {
			t.Errorf("GET %s = %d %s, want a 404 problem", p, r.Code, r.Header().Get("Content-Type"))
		}
	}
	if r := env.Do(apitest.Request{Method: http.MethodGet, Path: "/up"}); r.Code != http.StatusOK {
		t.Errorf("/up = %d in a backend-only app", r.Code)
	}
}
