package tests

import (
	"net/http"
	"strings"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/business/domain/userbus"
	"github.com/serhii12/keelson/business/sdk/dbtest"
	"github.com/serhii12/keelson/business/sdk/sqldb"
)

func Test_CrossTenantIsolation(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")
	bob := env.SignUp("bob")

	secret := createProject(t, env, alice, "alice secret")
	missing := "01945a3c-0000-7000-8000-000000000000"

	for _, bobCred := range []apitest.Request{
		{Cookie: bob.Cookie},
		{Bearer: env.Bearer(bob, "projects:read", "projects:write")},
	} {
		for _, tc := range []struct{ method, body string }{
			{http.MethodGet, ""},
			{http.MethodPatch, `{"name":"pwned"}`},
			{http.MethodDelete, ""},
		} {
			do := func(id string) (int, string) {
				r := bobCred
				r.Method, r.Path, r.Body = tc.method, "/api/v1/projects/"+id, tc.body
				r.Headers = map[string]string{"If-Match": `"1"`}
				w := env.Do(r)
				return w.Code, stripTrace(w.Body.String())
			}
			gotCode, gotBody := do(secret.ID)
			wantCode, wantBody := do(missing)
			if gotCode != http.StatusNotFound || gotCode != wantCode || gotBody != wantBody {
				t.Errorf("%s other tenant: got %d %s, want the same as missing: %d %s", tc.method, gotCode, gotBody, wantCode, wantBody)
			}
		}

		r := bobCred
		r.Method, r.Path = http.MethodGet, "/api/v1/projects"
		if w := env.Do(r); w.Code != http.StatusOK || decode[projectPage](t, w.Body.Bytes()).Items != nil && len(decode[projectPage](t, w.Body.Bytes()).Items) != 0 {
			t.Errorf("list leaked another tenant's projects: %s", w.Body)
		}
	}

	w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects/" + secret.ID, Cookie: alice.Cookie})
	if w.Code != http.StatusOK || decode[project](t, w.Body.Bytes()).Name != "alice secret" {
		t.Fatalf("owner lost access or data changed: %d %s", w.Code, w.Body)
	}
}

func Test_RowLevelSecurity(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")
	bob := env.SignUp("bob")
	createProject(t, env, alice, "a1")
	createProject(t, env, bob, "b1")
	checkEveryTenantTable(t, env)

	ctx := t.Context()
	count := func(tenant *uuid.UUID) int {
		var n int
		err := pgx.BeginFunc(ctx, env.DB.Pool, func(tx pgx.Tx) error {
			if tenant != nil {
				if err := sqldb.SetTenant(ctx, tx, *tenant); err != nil {
					return err
				}
			}
			// tenant:exempt this test proves RLS works without the filter.
			return tx.QueryRow(ctx, `SELECT count(*) FROM projects`).Scan(&n)
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	if n := count(nil); n != 0 {
		t.Errorf("no tenant set: want 0 rows, got %d", n)
	}
	if n := count(&alice.TenantID); n != 1 {
		t.Errorf("alice's tenant: want 1 row, got %d", n)
	}

	var superuser, bypass bool
	if err := env.DB.Pool.QueryRow(ctx, `SELECT rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&superuser, &bypass); err != nil {
		t.Fatal(err)
	}
	if superuser || bypass {
		t.Fatal("the app role must not be superuser or BYPASSRLS, or every policy is ignored")
	}

	_, err := env.DB.Pool.Exec(ctx, `INSERT INTO projects (id, tenant_id, owner_id, name, created_at, updated_at) VALUES ($1, $2, $3, 'x', now(), now())`,
		uuid.NewV7(), bob.TenantID, alice.User.ID)
	if err == nil {
		t.Fatal("an insert outside a tenant transaction must fail the RLS WITH CHECK")
	}
}

// rlsExempt lists the tables that have tenant_id and no Row-Level Security.
// ADR 0019 gives the full reasons.
var rlsExempt = map[string]string{
	"sessions": "the token hash is the credential; lookups run before any tenant is known and never list rows",
}

// extraPolicies are the policies a tenant table may have besides
// tenant_isolation. Each one opens rows to a scope other than one tenant,
// so a new one must be added here, with its command and scope, on purpose.
var extraPolicies = map[string]struct{ cmd, scope string }{
	"memberships.own_memberships":      {"SELECT", "app.user_id"},
	"audit_events.tenantless_insert":   {"INSERT", "tenant_id IS NULL"},
	"jobs.platform":                    {"ALL", "app.platform"},
	"idempotency_keys.platform_sweep":  {"SELECT", "app.platform"},
	"idempotency_keys.platform_delete": {"DELETE", "app.platform"},
	"used_nonces.platform_sweep":       {"SELECT", "app.platform"},
	"used_nonces.platform_delete":      {"DELETE", "app.platform"},
}

// checkEveryTenantTable reads the catalog, so a migration that adds a tenant
// table without RLS, drops or widens a policy, or disables or un-forces RLS
// fails here.
func checkEveryTenantTable(t *testing.T, env *apitest.Env) {
	t.Helper()
	ctx := t.Context()
	rows, err := env.DB.Pool.Query(ctx, `SELECT c.relname, c.relrowsecurity, c.relforcerowsecurity
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace JOIN pg_attribute a ON a.attrelid = c.oid
		WHERE n.nspname = 'public' AND c.relkind IN ('r', 'p') AND a.attname = 'tenant_id' AND NOT a.attisdropped
		ORDER BY c.relname`)
	if err != nil {
		t.Fatal(err)
	}
	type table struct {
		name          string
		rls, forceRLS bool
	}
	tables, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (table, error) {
		var x table
		return x, r.Scan(&x.name, &x.rls, &x.forceRLS)
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, err = env.DB.Pool.Query(ctx, `SELECT tablename, policyname, cmd, coalesce(qual, ''), coalesce(with_check, '')
		FROM pg_policies WHERE schemaname = 'public'`)
	if err != nil {
		t.Fatal(err)
	}
	type policy struct{ table, name, cmd, using, check string }
	policies, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (policy, error) {
		var p policy
		return p, r.Scan(&p.table, &p.name, &p.cmd, &p.using, &p.check)
	})
	if err != nil {
		t.Fatal(err)
	}

	found := map[string]bool{}
	for _, tb := range tables {
		found[tb.name] = true
		if _, ok := rlsExempt[tb.name]; ok {
			continue
		}
		if !tb.rls || !tb.forceRLS {
			t.Errorf("%s has tenant_id but RLS on=%t forced=%t; enable and force it, or list it in rlsExempt with a reason", tb.name, tb.rls, tb.forceRLS)
		}
		isolated := false
		for _, p := range policies {
			if p.table != tb.name {
				continue
			}
			if p.name == "tenant_isolation" {
				isolated = p.cmd == "ALL" && isTenantCheck(p.using) && isTenantCheck(p.check)
				continue
			}
			want, ok := extraPolicies[p.table+"."+p.name]
			if !ok || p.cmd != want.cmd || !strings.Contains(p.using+p.check, want.scope) || strings.Contains(p.using+p.check, " OR ") {
				t.Errorf("%s has policy %s (%s USING %q CHECK %q) that is not in extraPolicies", tb.name, p.name, p.cmd, p.using, p.check)
			}
		}
		if !isolated {
			t.Errorf("%s has no tenant_isolation policy for every command that compares tenant_id with app.tenant_id", tb.name)
		}

		var n int
		// tenant:exempt this test proves RLS hides every row when no scope is set.
		if err := pgx.BeginFunc(ctx, env.DB.Pool, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM `+pgx.Identifier{tb.name}.Sanitize()).Scan(&n)
		}); err != nil || n != 0 {
			t.Errorf("%s: with no scope set the app role sees %d rows (%v), want 0", tb.name, n, err)
		}
	}
	for name := range rlsExempt {
		if !found[name] {
			t.Errorf("rlsExempt lists %s, which has no tenant_id column; remove it", name)
		}
	}
}

func isTenantCheck(expr string) bool {
	return strings.Contains(expr, "tenant_id = (NULLIF(current_setting('app.tenant_id'::text, true), ''::text))::uuid") &&
		!strings.Contains(expr, " OR ")
}

func Test_TenantSwitch(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	alice := env.SignUp("alice")
	bob := env.SignUp("bob")
	createProject(t, env, bob, "bob's")

	if err := env.Users.Invite(t.Context(), userbus.Grant{TenantID: bob.TenantID, UserID: alice.User.ID, Role: userbus.RoleMember, By: bob.User.ID}); err != nil {
		t.Fatal(err)
	}

	w := env.Do(apitest.Request{Method: http.MethodPut, Path: "/api/v1/me/tenant", Cookie: alice.Cookie, Body: `{"tenant_id":"` + bob.TenantID.String() + `"}`})
	if w.Code != http.StatusOK {
		t.Fatalf("switch: %d %s", w.Code, w.Body)
	}

	w = env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects", Cookie: alice.Cookie})
	pg := decode[projectPage](t, w.Body.Bytes())
	if len(pg.Items) != 1 || pg.Items[0].Name != "bob's" {
		t.Fatalf("after switch alice must see bob's tenant: %s", w.Body)
	}

	w = env.Do(apitest.Request{Method: http.MethodDelete, Path: "/api/v1/projects/" + pg.Items[0].ID, Cookie: alice.Cookie})
	if w.Code != http.StatusForbidden {
		t.Fatalf("member deleting another's project: want 403, got %d", w.Code)
	}

	stranger := "01945a3c-0000-7000-8000-000000000000"
	w = env.Do(apitest.Request{Method: http.MethodPut, Path: "/api/v1/me/tenant", Cookie: alice.Cookie, Body: `{"tenant_id":"` + stranger + `"}`})
	if w.Code != http.StatusNotFound {
		t.Fatalf("switch to a tenant she is not in: want 404, got %d", w.Code)
	}
}

func Test_AppRoleCannotChangeSchema(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := t.Context()

	for _, q := range []string{
		`ALTER TABLE projects NO FORCE ROW LEVEL SECURITY`,
		`ALTER TABLE projects DISABLE ROW LEVEL SECURITY`,
		`DROP POLICY tenant_isolation ON projects`,
		`CREATE TABLE side_door (id int)`,
	} {
		if _, err := db.Pool.Exec(ctx, q); err == nil {
			t.Errorf("the app role ran %q; it must have DML rights only", q)
		}
	}
	var owned int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tableowner = current_user`).Scan(&owned); err != nil {
		t.Fatal(err)
	}
	if owned != 0 {
		t.Fatalf("the app role owns %d tables; a table owner can turn row-level security off", owned)
	}
}
