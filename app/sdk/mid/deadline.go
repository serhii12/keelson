package mid

import (
	"context"
	"net/http"
	"time"

	"github.com/serhii12/keelson/foundation/web"
)

// Deadline bounds the handler with d, so a slow query or call gives up
// instead of holding a connection. Zero turns it off. An event stream is
// not cut: it is written after the handler returns, on the request context,
// and ends on its own limit.
func Deadline(d time.Duration) web.MidFunc {
	return func(next web.HandlerFunc) web.HandlerFunc {
		if d <= 0 {
			return next
		}
		return func(ctx context.Context, r *http.Request) web.Encoder {
			ctx, cancel := context.WithTimeout(ctx, d)
			defer cancel()
			return next(ctx, r)
		}
	}
}
