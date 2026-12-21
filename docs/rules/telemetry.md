# Telemetry rules

The wide event, logs and outbound HTTP clients.

## Telemetry

- Add request facts to the wide event with `mid.AddEvent`. In a job or in business code, use `otel.AddEvent`. Prefix new names with `app.`.
- Log only at startup, at shutdown and for errors. Put everything else on the wide event. One exception: the job queue writes a `job queue` line once a minute with the age of the oldest due job. A stuck queue makes no wide event, so the alert needs a signal that does not depend on jobs running.
- Use `otel.HTTPClient` for a host from config. Use `safehttp.NewClient` for a URL that a user supplies. Both trace each call.
- Do not put prompt text, completion text, tokens or bodies on a span or in a log.

Enforcer: `Test_RootSpanCarriesTenant` fails when the root span loses `http.route`, `app.tenant_id` or `app.user_id`. `Test_EveryRequestIsObserved` fails when a health check, static file, router fallback or outer rejection gets no root span or no canonical log line. `Test_LogsHoldNoSecrets` fails when a secret reaches the logs. The rest: review only.
