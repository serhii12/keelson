// Package otel sets up OpenTelemetry tracing. Every request and job is a root
// span that carries the wide event.
package otel

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// Config selects the exporter and sampling.
type Config struct {
	ServiceName string
	Version     string
	Environment string
	// Endpoint is an OTLP/HTTP URL. Empty means spans are dropped and the
	// request logger writes the wide event as a JSON line instead.
	Endpoint    string
	SampleRatio float64
}

// Provider holds the tracer and a shutdown function that flushes spans.
type Provider struct {
	Tracer    trace.Tracer
	Exporting bool
	Shutdown  func(context.Context) error
}

// Init configures the global tracer provider and W3C propagation.
func Init(ctx context.Context, cfg Config) (*Provider, error) {
	// The ratio is on every span, so a backend can weight counts from
	// sampled traces back up.
	res := resource.NewSchemaless(
		attribute.String("service.name", cfg.ServiceName),
		attribute.String("service.version", cfg.Version),
		attribute.String("deployment.environment.name", cfg.Environment),
		attribute.Float64("app.sample_ratio", cfg.SampleRatio),
	)

	opts := []sdktrace.TracerProviderOption{
		sdktrace.WithResource(res),
		sdktrace.WithSampler(healthSampler{next: sdktrace.ParentBased(sdktrace.TraceIDRatioBased(cfg.SampleRatio))}),
	}

	exporting := false
	if cfg.Endpoint != "" {
		endpoint, err := tracesURL(cfg.Endpoint)
		if err != nil {
			return nil, err
		}
		exp, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(endpoint))
		if err != nil {
			return nil, fmt.Errorf("otel exporter: %w", err)
		}
		opts = append(opts, sdktrace.WithBatcher(exp))
		exporting = true
	}

	tp := sdktrace.NewTracerProvider(opts...)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))

	return &Provider{
		Tracer:    tp.Tracer(cfg.ServiceName),
		Exporting: exporting,
		Shutdown:  tp.Shutdown,
	}, nil
}

// HealthCheck marks the root span of a health check at start, so the
// sampler drops it: a proxy polls /up every second.
const HealthCheck = attribute.Key("app.health_check")

// healthSampler drops health check spans. A dropped span still has a trace
// ID, so the request's log line keeps one.
type healthSampler struct {
	next sdktrace.Sampler
}

func (h healthSampler) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	for _, a := range p.Attributes {
		if a.Key == HealthCheck && a.Value.AsBool() {
			return sdktrace.SamplingResult{Decision: sdktrace.Drop, Tracestate: trace.SpanContextFromContext(p.ParentContext).TraceState()}
		}
	}
	return h.next.ShouldSample(p)
}

func (h healthSampler) Description() string { return "HealthDrop{" + h.next.Description() + "}" }

// tracesURL treats a URL without a path as the collector base URL, as the
// OTEL_EXPORTER_OTLP_ENDPOINT spec does. WithEndpointURL alone would post to "/".
func tracesURL(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "", errors.New("otel: OTEL_EXPORTER_OTLP_ENDPOINT must be an absolute URL")
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/v1/traces"
	}
	return u.String(), nil
}

// TraceID returns the trace ID in ctx, or "".
func TraceID(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.HasTraceID() {
		return ""
	}
	return sc.TraceID().String()
}

// AddSpan starts a child span with the global tracer.
func AddSpan(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	return otel.Tracer("keelson").Start(ctx, name, trace.WithAttributes(attrs...))
}
