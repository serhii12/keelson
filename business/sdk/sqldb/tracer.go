package sqldb

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// Tracer is a pgx.QueryTracer that records the SQL template and never the
// bind values, which hold personal data and tokens.
type Tracer struct{}

type spanKey struct{}

type startedQuery struct {
	span  trace.Span
	start time.Time
}

// Stats counts queries for the wide event of one request or job.
type Stats struct {
	Count      atomic.Int64
	DurationNs atomic.Int64
}

type statsKey struct{}

// WithStats returns a context that collects query stats into s.
func WithStats(ctx context.Context, s *Stats) context.Context {
	return context.WithValue(ctx, statsKey{}, s)
}

// TraceQueryStart implements pgx.QueryTracer.
func (Tracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	ctx, span := otel.Tracer("sqldb").Start(ctx, "db.query",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("db.system.name", "postgresql"),
			attribute.String("db.query.text", data.SQL),
			attribute.Int("db.query.parameter_count", len(data.Args)),
		))
	return context.WithValue(ctx, spanKey{}, startedQuery{span: span, start: time.Now()})
}

// TraceQueryEnd implements pgx.QueryTracer.
func (Tracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	sq, ok := ctx.Value(spanKey{}).(startedQuery)
	if !ok {
		return
	}
	if data.Err != nil {
		sq.span.SetStatus(codes.Error, "query failed")
		sq.span.SetAttributes(attribute.String("error.type", errorType(data.Err)))
	}
	sq.span.End()

	if s, ok := ctx.Value(statsKey{}).(*Stats); ok {
		s.Count.Add(1)
		s.DurationNs.Add(int64(time.Since(sq.start)))
	}
}

// errorType never returns the driver message, which can echo bind values.
func errorType(err error) string {
	switch mapped := MapError(err); {
	case errors.Is(mapped, ErrNotFound), errors.Is(mapped, ErrDuplicate):
		return mapped.Error()
	}
	return "query_error"
}
