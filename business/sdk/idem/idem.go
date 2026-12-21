// Package idem stores Idempotency-Key results so a retried POST replays the
// first response instead of creating a second object.
package idem

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/serhii12/keelson/business/sdk/sqldb"
)

// Errors returned by Begin.
var (
	ErrInProgress = errors.New("idempotency: the first request with this key is still running")
	ErrMismatch   = errors.New("idempotency: the key was used with a different request")
)

// TTL is how long a key is remembered.
const TTL = 24 * time.Hour

// Key identifies a stored request.
type Key struct {
	TenantID uuid.UUID
	UserID   uuid.UUID
	Key      string
}

// Response is a stored response. Headers keeps only the headers that a
// replay must repeat, such as Location and ETag.
type Response struct {
	Status      int
	ContentType string
	Body        []byte
	Headers     map[string]string
}

// Begin claims k for requestHash and returns the stored response of a finished
// request. q must be the request transaction so a failed request leaves no key.
func Begin(ctx context.Context, q sqldb.Querier, k Key, requestHash []byte) (Response, bool, error) {
	// A concurrent duplicate blocks on the unique index. The lock timeout turns
	// that wait into ErrInProgress instead of holding the request open.
	if _, err := q.Exec(ctx, "SELECT set_config('lock_timeout', '250ms', true)"); err != nil {
		return Response{}, false, fmt.Errorf("idem: lock timeout: %w", err)
	}
	const insert = `INSERT INTO idempotency_keys (tenant_id, user_id, key, request_hash, status)
		VALUES ($1, $2, $3, $4, 'running') ON CONFLICT (tenant_id, user_id, key) DO NOTHING`
	tag, err := q.Exec(ctx, insert, k.TenantID, k.UserID, k.Key, requestHash)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "55P03" {
		return Response{}, false, ErrInProgress
	}
	if err != nil {
		return Response{}, false, fmt.Errorf("idem: begin: %w", err)
	}
	if _, err = q.Exec(ctx, "SELECT set_config('lock_timeout', '0', true)"); err != nil {
		return Response{}, false, fmt.Errorf("idem: lock timeout reset: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return Response{}, false, nil
	}

	const sel = `SELECT request_hash, status, response_status, response_type, response_body, response_headers, created_at
		FROM idempotency_keys WHERE tenant_id = $1 AND user_id = $2 AND key = $3`
	var hash, body []byte
	var status, ctype string
	var code int
	var headers map[string]string
	var created time.Time
	err = q.QueryRow(ctx, sel, k.TenantID, k.UserID, k.Key).Scan(&hash, &status, &code, &ctype, &body, &headers, &created)
	if errors.Is(err, pgx.ErrNoRows) {
		return Response{}, false, ErrInProgress // deleted between the two statements, so the client can retry
	}
	if err != nil {
		return Response{}, false, fmt.Errorf("idem: lookup: %w", err)
	}

	switch {
	case time.Since(created) > TTL:
		if err := Forget(ctx, q, k); err != nil {
			return Response{}, false, err
		}
		return Begin(ctx, q, k, requestHash)
	case !bytes.Equal(hash, requestHash):
		return Response{}, false, ErrMismatch
	case status == "running":
		return Response{}, false, ErrInProgress
	}
	return Response{Status: code, ContentType: ctype, Body: body, Headers: headers}, true, nil
}

// Finish stores the response for key.
func Finish(ctx context.Context, q sqldb.Querier, k Key, r Response) error {
	const sql = `UPDATE idempotency_keys
		SET status = 'done', response_status = $4, response_type = $5, response_body = $6, response_headers = $7
		WHERE tenant_id = $1 AND user_id = $2 AND key = $3`
	headers := r.Headers
	if headers == nil {
		headers = map[string]string{}
	}
	_, err := q.Exec(ctx, sql, k.TenantID, k.UserID, k.Key, r.Status, r.ContentType, r.Body, headers)
	return err
}

// Forget deletes key, so a failed request can be retried with the same key.
func Forget(ctx context.Context, q sqldb.Querier, k Key) error {
	const sql = `DELETE FROM idempotency_keys WHERE tenant_id = $1 AND user_id = $2 AND key = $3`
	_, err := q.Exec(ctx, sql, k.TenantID, k.UserID, k.Key)
	return err
}

// Sweep deletes the keys of every tenant that are older than TTL. Begin
// replaces an old key only when the same key comes back.
func Sweep(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	// tenant:exempt platform housekeeping across every tenant.
	const sql = `DELETE FROM idempotency_keys WHERE created_at < now() - $1::interval`
	var n int64
	err := sqldb.InPlatformTx(ctx, pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, sql, TTL.String())
		n = tag.RowsAffected()
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("idem: sweep: %w", err)
	}
	return n, nil
}
