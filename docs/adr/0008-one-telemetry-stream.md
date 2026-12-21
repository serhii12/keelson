# 0008. One telemetry stream: a wide event per request

Status: Accepted
Date: 2026-12-20

## Context

Logs, metrics and traces in three places are hard to join during an incident. Many small log lines per request also cost more than they show.

## Decision

- Each request and each job gets one OpenTelemetry root span. `mid.Observe` is the outermost handler, so health checks, static files, router fallbacks and the answers of the outer wrappers (413, cross-origin 403, CORS preflight) get the span and the log line too. The trace ID in a problem body is the trace ID of that span.
- Health checks (`/up`, `/livez`) keep a trace ID, but the sampler drops their spans and their log line is at debug level. The proxy polls `/up` every second.
- `mid.Errors` adds an `exception` event to the root span with `app.error.code`. A 4xx event has the client message. A 5xx event has only the type of the innermost cause, for example `*pgconn.PgError`, because the cause text can hold SQL, hosts or user data.
- The span carries the wide event attributes: `http.route`, `http.response.status_code`, `app.tenant_id`, `app.user_id`, `app.db.query_count`, `app.db.duration_ms`, `app.error.kind`, `app.event` and `app.job.*`.
- With `OTEL_EXPORTER_OTLP_ENDPOINT` set, spans go to that collector.
- With no exporter, the app writes the same attributes as one JSON log line per request and per job. The message is `canonical-log-line`.
- Other log lines are only for startup, shutdown and errors. Each one has the `trace_id`.
- Outbound HTTP gets a client span from `otel.Transport`, which also sends `traceparent`. Model calls get `gen_ai` spans (ADR 0013).
- In production the app sends OTLP/HTTP to `platform-otel`, the OpenTelemetry Collector that the Slipway platform runs on each server for every app (Slipway `templates/platform/otel/collector.yaml`). `OTEL_SERVICE_NAME` keeps the apps apart. The collector owns the backend choice, masks credential values and exposes its own metrics. `zarf/otel/alerts.md` lists the alerts for dropped data.
- Sampling: the app records every trace (`OTEL_SAMPLE_RATIO=1`) and puts the ratio on every span as the resource attribute `app.sample_ratio`. A head sampler decides at the start of the request, before an error is known, so it cannot keep every error trace. The collector decides with `tail_sampling` on the whole trace: it keeps every trace with an error, every trace over 2 s and 20 percent of the rest. `span_metrics` counts the spans before sampling, so the duration and error rates stay complete.
- The pgx tracer records the SQL template only, never bind values.
- The logger redacts sensitive keys.

## Consequences

- One query answers "which tenant got slow, on which route".
- No metrics backend is needed on day one.
- Every new attribute name must follow the `app.` prefix.

## Alternatives

- Separate Prometheus metrics, structured logs and traces. Rejected: three systems to run and join.
- A head sampling ratio below 1 in the app. Rejected: it drops error traces at random. Lower `OTEL_SAMPLE_RATIO` only when the volume from the app to the collector costs too much.

## Sources

- https://opentelemetry.io/docs/specs/semconv/http/http-spans/
- https://stripe.com/blog/canonical-log-lines
- https://opentelemetry.io/docs/concepts/sampling/
- https://github.com/open-telemetry/opentelemetry-collector-contrib/tree/main/processor/tailsamplingprocessor
- https://opentelemetry.io/docs/specs/semconv/exceptions/exceptions-spans/
