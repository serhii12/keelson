package idem_test

import (
	"context"
	"testing"
	"uuid"

	"github.com/serhii12/keelson/business/sdk/dbtest"
	"github.com/serhii12/keelson/business/sdk/idem"
	"github.com/serhii12/keelson/business/sdk/nonce"
)

func TestSweepsDeleteOnlyExpiredRowsOfEveryTenant(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()
	admin := db.Admin(t)

	ta, tb, user := uuid.NewV7(), uuid.NewV7(), uuid.NewV7()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO tenants (id, name) VALUES ($1, 'a'), ($2, 'b')`, []any{ta, tb}},
		{`INSERT INTO users (id, issuer, subject) VALUES ($1, 'i', 's')`, []any{user}},
		{`INSERT INTO idempotency_keys (tenant_id, user_id, key, request_hash, status, created_at) VALUES
			($1, $3, 'old', '\x00', 'done', now() - interval '25 hours'),
			($2, $3, 'old', '\x00', 'done', now() - interval '25 hours'),
			($1, $3, 'new', '\x00', 'done', now())`, []any{ta, tb, user}},
		{`INSERT INTO used_nonces (tenant_id, nonce, expires_at) VALUES
			($1, 'old', now() - interval '1 minute'), ($2, 'old', now() - interval '1 minute'), ($1, 'new', now() + interval '5 minutes')`, []any{ta, tb}},
	} {
		if _, err := admin.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}

	if n, err := idem.Sweep(ctx, db.Pool); err != nil || n != 2 {
		t.Fatalf("idempotency sweep deleted %d (%v), want the 2 expired keys of both tenants", n, err)
	}
	if n, err := nonce.Sweep(ctx, db.Pool); err != nil || n != 2 {
		t.Fatalf("nonce sweep deleted %d (%v), want the 2 expired nonces of both tenants", n, err)
	}
	var keys, nonces int
	if err := admin.QueryRow(ctx, `SELECT (SELECT count(*) FROM idempotency_keys), (SELECT count(*) FROM used_nonces)`).Scan(&keys, &nonces); err != nil {
		t.Fatal(err)
	}
	if keys != 1 || nonces != 1 {
		t.Fatalf("after the sweeps %d keys and %d nonces remain, want the 1 fresh row of each", keys, nonces)
	}
}
