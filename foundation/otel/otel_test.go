package otel_test

import (
	"testing"

	"go.opentelemetry.io/otel/trace"

	"github.com/serhii12/keelson/foundation/otel"
)

func TestHealthChecksAreNotExported(t *testing.T) {
	t.Parallel()
	tp, err := otel.Init(t.Context(), otel.Config{ServiceName: "test", SampleRatio: 1})
	if err != nil {
		t.Fatal(err)
	}
	_, health := tp.Tracer.Start(t.Context(), "GET /up", trace.WithAttributes(otel.HealthCheck.Bool(true)))
	_, api := tp.Tracer.Start(t.Context(), "GET /api/v1/projects", trace.WithAttributes(otel.HealthCheck.Bool(false)))
	defer health.End()
	defer api.End()

	if health.IsRecording() || !health.SpanContext().HasTraceID() {
		t.Fatal("a health check span must be dropped but keep a trace ID for its log line")
	}
	if !api.IsRecording() {
		t.Fatal("with ratio 1 every other span must be kept")
	}
}
