package mid

import (
	"context"
	"net/http"
	"runtime/debug"

	"github.com/serhii12/keelson/app/sdk/errs"
	"github.com/serhii12/keelson/foundation/web"
)

// Panics turns a panic in the handler into a 500 that carries the stack for the log.
func Panics() web.MidFunc {
	return func(next web.HandlerFunc) web.HandlerFunc {
		return func(ctx context.Context, r *http.Request) (resp web.Encoder) {
			defer func() {
				if rec := recover(); rec != nil {
					panics.Add(1)
					resp = errs.Errorf(errs.Internal, "PANIC [%v] TRACE[%s]", rec, debug.Stack())
				}
			}()
			return next(ctx, r)
		}
	}
}
