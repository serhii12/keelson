package otel

import (
	"context"
	"log/slog"
	"sync"

	"go.opentelemetry.io/otel/attribute"
)

// CanonicalLine is the message of the one log line per request or job that
// replaces the root span when no exporter runs.
const CanonicalLine = "canonical-log-line"

// Event is the wide event of one request or job. Code below the root span
// adds attributes to it, and the root span or the canonical log line carries them.
type Event struct {
	mu    sync.Mutex
	attrs []attribute.KeyValue
}

type eventKey struct{}

// WithEvent returns ctx carrying e.
func WithEvent(ctx context.Context, e *Event) context.Context {
	return context.WithValue(ctx, eventKey{}, e)
}

// AddEvent adds attributes to the wide event in ctx. Outside a request or
// job it does nothing.
func AddEvent(ctx context.Context, attrs ...attribute.KeyValue) {
	e, ok := ctx.Value(eventKey{}).(*Event)
	if !ok {
		return
	}
	e.mu.Lock()
	e.attrs = append(e.attrs, attrs...)
	e.mu.Unlock()
}

// Attrs returns a copy of the attributes added so far.
func (e *Event) Attrs() []attribute.KeyValue {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]attribute.KeyValue(nil), e.attrs...)
}

// LogCanonical writes attrs as one canonical log line.
func LogCanonical(ctx context.Context, log *slog.Logger, level slog.Level, attrs []attribute.KeyValue) {
	args := make([]slog.Attr, 0, len(attrs))
	for _, a := range attrs {
		args = append(args, slog.Any(string(a.Key), a.Value.AsInterface()))
	}
	log.LogAttrs(ctx, level, CanonicalLine, args...)
}
