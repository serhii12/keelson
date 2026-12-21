// Package mid holds the middleware. app/sdk/mux fixes their order for every route.
package mid

import (
	"context"
	"net/http"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/web"
)

// Wide is the wide event of one request. It goes to the root span, or to one
// log line when no exporter runs.
type Wide struct {
	Start   time.Time
	DB      sqldb.Stats
	event   otel.Event
	mu      sync.Mutex
	errKind string
}

type wideKey struct{}

func withWide(ctx context.Context, w *Wide) context.Context {
	return otel.WithEvent(context.WithValue(ctx, wideKey{}, w), &w.event)
}

// GetWide returns the wide event, or nil outside a request.
func GetWide(ctx context.Context) *Wide {
	w, ok := ctx.Value(wideKey{}).(*Wide)
	if !ok {
		return nil
	}
	return w
}

// AddEvent adds attributes to the request's wide event.
func AddEvent(ctx context.Context, attrs ...attribute.KeyValue) {
	otel.AddEvent(ctx, attrs...)
}

func (w *Wide) setErrKind(kind string) {
	w.mu.Lock()
	w.errKind = kind
	w.mu.Unlock()
}

func (w *Wide) snapshot() ([]attribute.KeyValue, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.event.Attrs(), w.errKind
}

type httpStatus interface{ HTTPStatus() int }

// statusOf mirrors web.Respond.
func statusOf(resp web.Encoder) int {
	switch v := resp.(type) {
	case nil:
		return http.StatusNoContent
	case httpStatus:
		return v.HTTPStatus()
	case error:
		return http.StatusInternalServerError
	}
	return http.StatusOK
}

func isError(resp web.Encoder) bool {
	_, ok := resp.(error)
	return ok
}
