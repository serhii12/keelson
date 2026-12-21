package mid

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/errs"
	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/web"
)

// Errors turns any error into a problem document. A 5xx always gets the same
// generic body, and the real error goes to the log under the same trace ID.
func Errors(log *slog.Logger) web.MidFunc {
	return func(next web.HandlerFunc) web.HandlerFunc {
		return func(ctx context.Context, r *http.Request) web.Encoder {
			resp := next(ctx, r)

			err, ok := resp.(error)
			if !ok {
				return resp
			}

			appErr := classify(err)
			traceID := otel.TraceID(ctx)
			appErr.TraceID = traceID

			if w := GetWide(ctx); w != nil {
				w.setErrKind(kindOf(appErr))
			}
			recordOnSpan(ctx, appErr)

			if appErr.HTTPStatus() >= 500 {
				if !appErr.IsDisabled() {
					log.ErrorContext(ctx, "request failed",
						"err", err.Error(),
						"source_file", appErr.FileName,
						"source_func", appErr.FuncName)
				}
				return errs.Generic(appErr, traceID)
			}

			return appErr
		}
	}
}

// recordOnSpan adds the OpenTelemetry exception event. A 4xx message is
// written for the client and safe to keep. A 5xx cause can hold SQL, hosts
// or user data, so only its type and the code go on the span.
func recordOnSpan(ctx context.Context, e *errs.Error) {
	status := e.HTTPStatus()
	code := web.ProblemCode(status)
	msg, typ := e.Message, "app"
	if status >= 500 {
		msg, typ = code, rootType(e)
	}
	trace.SpanFromContext(ctx).AddEvent("exception", trace.WithAttributes(
		attribute.String("exception.type", typ),
		attribute.String("exception.message", msg),
		attribute.String("app.error.code", code),
	))
}

// rootType names the type of the innermost cause, such as *pgconn.PgError.
func rootType(err error) string {
	for {
		next := errors.Unwrap(err)
		if next == nil {
			return fmt.Sprintf("%T", err)
		}
		err = next
	}
}

func classify(err error) *errs.Error {
	if errors.Is(err, auth.ErrUnauthenticated) {
		return errs.Wrap(errs.Unauthenticated, err, "Authentication required.")
	}
	return errs.From(err)
}

func kindOf(e *errs.Error) string {
	s := e.HTTPStatus()
	switch {
	case s >= 500:
		return "internal"
	case s == http.StatusUnauthorized:
		return "unauthenticated"
	case s == http.StatusForbidden:
		return "forbidden"
	case s == http.StatusNotFound:
		return "not_found"
	case s == http.StatusTooManyRequests:
		return "rate_limited"
	}
	return "client_error"
}
