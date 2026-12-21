// Package nonce makes a signed token single use. The first Use stores the
// nonce on the caller's transaction; a replay finds it and fails.
package nonce

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/serhii12/keelson/business/sdk/sqldb"
)

// ErrUsed means the nonce was used before.
var ErrUsed = errors.New("nonce: already used")

// Use records nonce for the tenant until expires. Call it on the transaction
// of the work the token allows, so a failed call leaves the token unused.
func Use(ctx context.Context, q sqldb.Querier, tenantID uuid.UUID, nonce string, expires time.Time) error {
	const prune = `DELETE FROM used_nonces WHERE tenant_id = $1 AND expires_at < now()`
	if _, err := q.Exec(ctx, prune, tenantID); err != nil {
		return fmt.Errorf("nonce: prune: %w", err)
	}
	const insert = `INSERT INTO used_nonces (tenant_id, nonce, expires_at) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`
	tag, err := q.Exec(ctx, insert, tenantID, nonce, expires)
	if err != nil {
		return fmt.Errorf("nonce: use: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrUsed
	}
	return nil
}

// Sweep deletes the expired nonces of every tenant. Use prunes only the
// caller's tenant, so a tenant that stops confirming keeps its rows until a
// sweep.
func Sweep(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	// tenant:exempt platform housekeeping across every tenant.
	const sql = `DELETE FROM used_nonces WHERE expires_at < now()`
	var n int64
	err := sqldb.InPlatformTx(ctx, pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, sql)
		n = tag.RowsAffected()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("nonce: sweep: %w", err)
	}
	return n, nil
}
