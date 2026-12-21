package sqldb_test

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/serhii12/keelson/business/sdk/dbtest"
	"github.com/serhii12/keelson/business/sdk/sqldb"
)

func TestScopesShowOnlyTheirRows(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()
	admin := db.Admin(t)

	ta, tb := uuid.NewV7(), uuid.NewV7()
	alice, bob := uuid.NewV7(), uuid.NewV7()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO tenants (id, name) VALUES ($1, 'a'), ($2, 'b')`, []any{ta, tb}},
		{`INSERT INTO users (id, issuer, subject) VALUES ($1, 'i', 'alice'), ($2, 'i', 'bob')`, []any{alice, bob}},
		{`INSERT INTO memberships (tenant_id, user_id, role) VALUES ($1, $3, 'owner'), ($2, $3, 'member'), ($2, $4, 'owner')`, []any{ta, tb, alice, bob}},
		{`INSERT INTO jobs (id, tenant_id, kind) VALUES ($1, $3, 'k'), ($2, $4, 'k')`, []any{uuid.NewV7(), uuid.NewV7(), ta, tb}},
		{`INSERT INTO audit_events (id, tenant_id, action, outcome) VALUES ($1, $3, 'a', 'ok'), ($2, NULL, 'auth.login', 'failure')`, []any{uuid.NewV7(), uuid.NewV7(), ta}},
	} {
		if _, err := admin.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}

	count := func(scope func(pgx.Tx) error, table string) int {
		t.Helper()
		var n int
		// tenant:exempt this test proves what each scope shows without a filter.
		err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
			if err := scope(tx); err != nil {
				return err
			}
			return tx.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n)
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	none := func(pgx.Tx) error { return nil }
	asUser := func(id uuid.UUID) func(pgx.Tx) error {
		return func(tx pgx.Tx) error { return sqldb.SetUser(ctx, tx, id) }
	}
	platform := func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "SELECT set_config('app.platform', 'on', true)")
		return err
	}

	for _, tc := range []struct {
		name  string
		scope func(pgx.Tx) error
		table string
		want  int
	}{
		{"no scope sees no membership", none, "memberships", 0},
		{"no scope sees no job", none, "jobs", 0},
		{"no scope sees no audit event", none, "audit_events", 0},
		{"a user sees only their own memberships, in every tenant", asUser(alice), "memberships", 2},
		{"the user scope opens no job", asUser(alice), "jobs", 0},
		{"the platform sees every tenant's jobs", platform, "jobs", 2},
		{"the platform reads no audit event", platform, "audit_events", 0},
		{"the platform reads no membership", platform, "memberships", 0},
	} {
		if got := count(tc.scope, tc.table); got != tc.want {
			t.Errorf("%s: %s count = %d, want %d", tc.name, tc.table, got, tc.want)
		}
	}

	err := sqldb.InTenantTx(ctx, db.Pool, ta, func(tx pgx.Tx) error { return sqldb.SetTenant(ctx, tx, tb) })
	if !errors.Is(err, sqldb.ErrOtherTenant) {
		t.Fatalf("a transaction for one tenant switched to another: %v", err)
	}
	if err := sqldb.InTenantTx(ctx, db.Pool, ta, func(tx pgx.Tx) error { return sqldb.SetTenant(ctx, tx, ta) }); err != nil {
		t.Fatalf("setting the same tenant again: %v", err)
	}
}
