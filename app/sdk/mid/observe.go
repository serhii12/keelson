package mid

import (
	"log/slog"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"time"

	otelapi "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/foundation/otel"
)

// ObserveConfig configures Observe. Health lists the paths that a proxy
// polls; they are not exported as spans and log at debug.
type ObserveConfig struct {
	Log       *slog.Logger
	Tracer    trace.Tracer
	Exporting bool
	Version   string
	Health    []string
}

// Observe is the outermost handler. Every request gets a root span, a wide
// event and a canonical log line, including health checks, static files,
// router fallbacks and the answers of the outer wrappers (413, cross-origin
// 403, CORS preflight). With an exporter, the line is written only for 5xx.
// It never logs the query string, headers or body, which can hold tokens.
func Observe(next http.Handler, cfg ObserveConfig) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		health := slices.Contains(cfg.Health, r.URL.Path)
		ctx := otelapi.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		ctx, span := cfg.Tracer.Start(ctx, r.Method,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(
				attribute.String("http.request.method", r.Method),
				attribute.String("app.version", cfg.Version),
				otel.HealthCheck.Bool(health),
			))
		defer span.End()

		wide := &Wide{Start: start}
		ctx = withWide(ctx, wide)
		ctx = sqldb.WithStats(ctx, &wide.DB)
		sw := &statusWriter{ResponseWriter: w}
		r = r.WithContext(ctx)

		next.ServeHTTP(sw, r)

		// The router sets r.Pattern on this request; the template keeps the
		// span name and the metric key bounded, unlike the raw path.
		route := r.Pattern
		if route == "" {
			route = "unmatched"
		}
		status := sw.code()
		extra, errKind := wide.snapshot()
		if errKind == "" {
			errKind = kindOfStatus(status)
		}
		attrs := append([]attribute.KeyValue{
			attribute.String("http.request.method", r.Method),
			attribute.String("http.route", route),
			attribute.Int("http.response.status_code", status),
			attribute.String("app.version", cfg.Version),
			attribute.Int64("app.db.query_count", wide.DB.Count.Load()),
			attribute.Int64("app.db.duration_ms", time.Duration(wide.DB.DurationNs.Load()).Milliseconds()),
		}, extra...)
		if errKind != "" {
			attrs = append(attrs, attribute.String("app.error.kind", errKind))
		}

		span.SetName(route)
		span.SetAttributes(attrs...)
		if status >= 500 {
			span.SetStatus(codes.Error, errKind)
		}
		count(route, status)

		// A health 503 is the normal answer while migrating or draining, and
		// the proxy asks every second, so it never logs above debug.
		level := slog.LevelInfo
		switch {
		case health:
			level = slog.LevelDebug
		case status >= 500:
			level = slog.LevelError
		case cfg.Exporting:
			return
		}
		attrs = append(attrs, attribute.Int64("duration_ms", time.Since(start).Milliseconds()))
		otel.LogCanonical(ctx, cfg.Log, level, attrs)
	})
}

// kindOfStatus names the error of a response that no handler classified,
// such as a rejection by an outer wrapper or a router fallback.
func kindOfStatus(status int) string {
	switch {
	case status < 400:
		return ""
	case status >= 500:
		return "internal"
	}
	switch status {
	case http.StatusUnauthorized:
		return "unauthenticated"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusMethodNotAllowed:
		return "method_not_allowed"
	case http.StatusRequestEntityTooLarge:
		return "payload_too_large"
	case http.StatusTooManyRequests:
		return "rate_limited"
	}
	return "client_error"
}

// statusWriter records the status. Unwrap lets http.ResponseController
// reach the connection, so event streams can flush and move deadlines.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(status int) {
	if s.status == 0 {
		s.status = status
	}
	s.ResponseWriter.WriteHeader(status)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusWriter) code() int {
	if s.status == 0 {
		return http.StatusOK
	}
	return s.status
}

func count(route string, status int) {
	requests.Add(route+" "+strconv.Itoa(status/100)+"xx", 1)
	total.Add(1)
	if total.Value()%1000 == 1 {
		goroutines.Set(int64(runtime.NumGoroutine()))
	}
}
