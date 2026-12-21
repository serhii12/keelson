package tests

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/business/sdk/sqldb"
)

type project struct {
	ID          string `json:"id"`
	OwnerID     string `json:"owner_id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
	Version     int    `json:"version"`
}

type projectPage struct {
	Items      []project `json:"items"`
	NextCursor string    `json:"next_cursor"`
}

func decode[T any](t *testing.T, body []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return v
}

func createProject(t *testing.T, env *apitest.Env, p apitest.Person, name string) project {
	t.Helper()
	w := env.Do(apitest.Request{Method: http.MethodPost, Path: "/api/v1/projects", Cookie: p.Cookie, Body: fmt.Sprintf(`{"name":%q}`, name)})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	return decode[project](t, w.Body.Bytes())
}

func Test_Projects(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")

	w := env.Do(apitest.Request{Method: http.MethodPost, Path: "/api/v1/projects", Cookie: alice.Cookie, Body: `{"name":"  Apollo  ","description":"moon"}`})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: want 201, got %d %s", w.Code, w.Body)
	}
	created := decode[project](t, w.Body.Bytes())
	if created.Name != "Apollo" || created.Version != 1 || created.OwnerID != alice.User.ID.String() {
		t.Fatalf("unexpected project: %+v", created)
	}
	if loc := w.Header().Get("Location"); loc != "/api/v1/projects/"+created.ID {
		t.Fatalf("Location: %q", loc)
	}

	w = env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects/" + created.ID, Cookie: alice.Cookie})
	if w.Code != http.StatusOK || w.Header().Get("ETag") != `"1"` {
		t.Fatalf("get: %d etag=%q", w.Code, w.Header().Get("ETag"))
	}

	path := "/api/v1/projects/" + created.ID

	w = env.Do(apitest.Request{Method: http.MethodPatch, Path: path, Cookie: alice.Cookie, Body: `{"name":"Artemis"}`})
	if w.Code != http.StatusPreconditionRequired {
		t.Fatalf("update without If-Match: want 428, got %d", w.Code)
	}

	update := apitest.Request{
		Method: http.MethodPatch, Path: path, Cookie: alice.Cookie,
		Body: `{"name":"Artemis"}`, Headers: map[string]string{"If-Match": `"1"`},
	}
	w = env.Do(update)
	if w.Code != http.StatusOK {
		t.Fatalf("update: want 200, got %d %s", w.Code, w.Body)
	}
	if got := decode[project](t, w.Body.Bytes()); got.Name != "Artemis" || got.Version != 2 || got.Description != "moon" {
		t.Fatalf("unexpected: %+v", got)
	}
	if w = env.Do(update); w.Code != http.StatusPreconditionFailed {
		t.Fatalf("stale If-Match: want 412, got %d", w.Code)
	}

	if w = env.Do(apitest.Request{Method: http.MethodDelete, Path: path, Cookie: alice.Cookie}); w.Code != http.StatusNoContent {
		t.Fatalf("delete: want 204, got %d %s", w.Code, w.Body)
	}
	if w = env.Do(apitest.Request{Method: http.MethodGet, Path: path, Cookie: alice.Cookie}); w.Code != http.StatusNotFound {
		t.Fatalf("after delete: want 404, got %d", w.Code)
	}
}

func Test_ProjectsPaging(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")
	for _, n := range []string{"delta", "alpha", "charlie", "bravo", "echo"} {
		createProject(t, env, alice, n)
	}

	var names []string
	path := "/api/v1/projects?sort=name&limit=2"
	for range 5 {
		w := env.Do(apitest.Request{Method: http.MethodGet, Path: path, Cookie: alice.Cookie})
		if w.Code != http.StatusOK {
			t.Fatalf("list: %d %s", w.Code, w.Body)
		}
		pg := decode[projectPage](t, w.Body.Bytes())
		for _, p := range pg.Items {
			names = append(names, p.Name)
		}
		if pg.NextCursor == "" {
			break
		}
		path = "/api/v1/projects?sort=name&limit=2&cursor=" + pg.NextCursor
	}

	want := "[alpha bravo charlie delta echo]"
	if got := fmt.Sprint(names); got != want {
		t.Fatalf("paging by name: got %s, want %s", got, want)
	}

	w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects?q=har", Cookie: alice.Cookie})
	if pg := decode[projectPage](t, w.Body.Bytes()); len(pg.Items) != 1 || pg.Items[0].Name != "charlie" {
		t.Fatalf("filter: %s", w.Body)
	}

	w = env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects?q=%25", Cookie: alice.Cookie})
	if pg := decode[projectPage](t, w.Body.Bytes()); len(pg.Items) != 0 {
		t.Fatalf("q=%% must match nothing, got %s", w.Body)
	}
}

func Test_BearerScopes(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")

	read := env.Bearer(alice, auth.ScopeProjectsRead)
	w := env.Do(apitest.Request{Method: http.MethodPost, Path: "/api/v1/projects", Bearer: read, Body: `{"name":"x"}`})
	if w.Code != http.StatusForbidden {
		t.Fatalf("read scope POST: want 403, got %d", w.Code)
	}

	write := env.Bearer(alice, auth.ScopeProjectsRead, auth.ScopeProjectsWrite)
	w = env.Do(apitest.Request{Method: http.MethodPost, Path: "/api/v1/projects", Bearer: write, Body: `{"name":"x"}`})
	if w.Code != http.StatusCreated {
		t.Fatalf("write scope POST: want 201, got %d %s", w.Code, w.Body)
	}
}

func Test_FailedWriteLeavesNoAuditOrJob(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")
	ctx := t.Context()

	// The job insert passes, then COMMIT fails: the latest point a write can fail.
	for _, q := range []string{
		`CREATE FUNCTION fail_commit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'commit refused'; END $$`,
		`CREATE CONSTRAINT TRIGGER fail_commit AFTER INSERT ON jobs DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION fail_commit()`,
	} {
		if _, err := env.DB.Owner.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	w := env.Do(apitest.Request{
		Method: http.MethodPost, Path: "/api/v1/projects", Cookie: alice.Cookie, Body: `{"name":"Never"}`,
		Headers: map[string]string{"Idempotency-Key": "k-never"},
	})
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("a refused commit must fail the request: %d %s", w.Code, w.Body)
	}

	var projects, audits, jobs, keys int
	err := sqldb.InTenantTx(ctx, env.DB.Pool, alice.TenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM projects WHERE tenant_id = $1),
			(SELECT count(*) FROM audit_events WHERE tenant_id = $1 AND action = 'project.create'),
			(SELECT count(*) FROM jobs WHERE tenant_id = $1 AND kind = 'project.created'),
			(SELECT count(*) FROM idempotency_keys WHERE tenant_id = $1)`, alice.TenantID).Scan(&projects, &audits, &jobs, &keys)
	})
	if err != nil {
		t.Fatal(err)
	}
	if projects+audits+jobs+keys != 0 {
		t.Fatalf("a failed write left %d projects, %d audit rows, %d jobs and %d idempotency keys", projects, audits, jobs, keys)
	}
}
