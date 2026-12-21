package mid

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/errs"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/foundation/web"
)

type txKey struct{}

var errRollback = errors.New("rollback")

// GetTx returns the request transaction.
func GetTx(ctx context.Context) (pgx.Tx, error) {
	tx, ok := ctx.Value(txKey{}).(pgx.Tx)
	if !ok {
		return nil, errs.Errorf(errs.Internal, "route has no transaction middleware")
	}
	return tx, nil
}

// Transaction runs the handler in one transaction scoped to the principal's
// tenant and commits only on success. Tenant routes reach the database only
// through it, so no handler can forget to set the tenant.
func Transaction(pool *pgxpool.Pool) web.MidFunc {
	return func(next web.HandlerFunc) web.HandlerFunc {
		return func(ctx context.Context, r *http.Request) web.Encoder {
			p, ok := auth.GetPrincipal(ctx)
			if !ok {
				return errs.Errorf(errs.Internal, "transaction middleware needs an authenticated route")
			}

			var resp web.Encoder
			err := sqldb.InTenantTx(ctx, pool, p.TenantID, func(tx pgx.Tx) error {
				resp = next(context.WithValue(ctx, txKey{}, tx), r)
				if isError(resp) {
					return errRollback
				}
				return nil
			})

			switch {
			case errors.Is(err, errRollback):
				return resp
			case err != nil:
				return errs.Wrap(errs.Internal, err, "")
			}
			return resp
		}
	}
}
