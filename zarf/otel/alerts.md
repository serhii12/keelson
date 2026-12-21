# Alerts

Put these rules in the alerting tool of the backend that `OTEL_BACKEND_ENDPOINT` points to. The metric names are from otelcol-contrib 0.167.0, in the Prometheus form that an OTLP backend such as Grafana Cloud gives them. Each rule has its first steps below the tables.

Pages go to a channel that wakes you. Warnings go to email.

## App health

The `span_metrics` connector of the shared collector (Slipway `templates/platform/otel/collector.yaml`) counts every request and job span before sampling. So these rules see all traffic, also the traces that tail sampling drops.

`E(w)` below is the share of server requests that ended in 5xx over the window `w`:

```promql
sum(rate(traces_span_metrics_calls_total{service_name="keelson", span_kind="SPAN_KIND_SERVER", http_response_status_code=~"5.."}[w]))
/
sum(rate(traces_span_metrics_calls_total{service_name="keelson", span_kind="SPAN_KIND_SERVER"}[w]))
```

The SLO: 99.5% of requests in 30 days end without 5xx. The error budget is 0.5%. The burn rules follow the multiwindow method of the Google SRE workbook: a long window proves that the burn is real, and a short window proves that it still goes on.

| Alert | Query | For | Severity | Why |
|---|---|---|---|---|
| 5xx rate high | `E(5m) > 0.05` and more than 1 request per second | 5m | page | More than 1 request in 20 fails now. |
| SLO fast burn | `E(1h) > 14.4 * 0.005 and E(5m) > 14.4 * 0.005` | 2m | page | At this rate, 2% of the 30-day budget is gone in 1 hour. |
| SLO slow burn | `E(6h) > 6 * 0.005 and E(30m) > 6 * 0.005` | 15m | warning | At this rate, 5% of the budget is gone in 6 hours. |
| Dead jobs | `sum by (app_job_kind) (increase(traces_span_metrics_calls_total{service_name="keelson", app_job_status="dead"}[15m])) > 0` | 0m | warning | A job used all its attempts, or failed with a permanent error. Nothing retries it. |
| Oldest job waits | Log rule, below | 5m | page | Workers claim no job, or claim them too slowly. |
| App unreachable | UptimeRobot HTTP check of `https://<app host>/up` every 5 minutes | 2 failed checks | page | All other rules go through the collector. Only an outside check fires when the whole server is down. |

The "Oldest job waits" rule reads the `job queue` log line that the app writes once a minute. `oldest_due_s` is the age of the oldest job that is due and not claimed. Jobs in retry backoff do not count. In LogQL:

```logql
max_over_time({service_name="keelson"} |= "job queue" | json | unwrap oldest_due_s [5m]) > 300
```

The stream selector depends on how the backend labels container logs. Match the container `keelson-web-*`.

## Telemetry pipeline

These rules tell you when the telemetry pipeline loses data. The collector sends its own metrics through the `prometheus/self` receiver in `collector.yaml`.

| Alert | Query | For | Severity | Why |
|---|---|---|---|---|
| Collector export fails | `sum(rate(otelcol_exporter_send_failed_spans[5m])) + sum(rate(otelcol_exporter_send_failed_metric_points[5m])) + sum(rate(otelcol_exporter_send_failed_log_records[5m])) > 0` | 10m | warning | The backend refuses or does not answer. The data is lost after the retries stop (300 s). |
| Collector queue full | `sum(rate(otelcol_exporter_enqueue_failed_spans[5m])) + sum(rate(otelcol_exporter_enqueue_failed_metric_points[5m])) + sum(rate(otelcol_exporter_enqueue_failed_log_records[5m])) > 0` | 5m | warning | The sending queue is full. The collector drops new data. |
| Collector queue near capacity | `max(otelcol_exporter_queue_size / otelcol_exporter_queue_capacity) > 0.8` | 10m | warning | The backend is slower than the input. The queue will fill. |
| Collector refuses data (memory) | `sum(rate(otelcol_processor_memory_limiter_refused_spans[5m])) + sum(rate(otelcol_processor_memory_limiter_refused_metric_points[5m])) + sum(rate(otelcol_processor_memory_limiter_refused_log_records[5m])) > 0` | 5m | warning | The memory limiter is active. The app receives errors and drops spans. |
| Collector refuses data (receiver) | `sum(rate(otelcol_receiver_refused_spans[5m])) + sum(rate(otelcol_receiver_refused_log_records[5m])) > 0` | 5m | warning | The OTLP receiver or the file log receiver refuses data. |
| Collector silent | `absent_over_time(otelcol_process_uptime[10m])` | 10m | page | The collector is down, or it cannot send anything, its own metrics included. Every app rule is blind now. |

Older collector releases named the memory limiter metrics `otelcol_processor_refused_*`. Version 0.167.0 does not have these names.

## First steps

Run the commands from a machine on the tailnet. `export DOCKER_HOST=ssh://deploy@prod-1` first. Each list is the first three steps. Stop and ask before a step that changes data.

### 5xx rate high, SLO fast burn, SLO slow burn

1. Find the routes. In the backend, split `E(5m)` by `http_route` and `app_error_kind`. One route points to a code path. All routes point to a shared part: the database, the identity provider or the server.
2. Check the release. Run `/release-check`. If the burn started with the last deploy, run the `rollback` workflow with the SHA before it.
3. Check the shared parts. `docker exec keelson-web-<sha> /app doctor` lists the database, migrations, identity provider and model checks. `docker stats --no-stream` shows memory and CPU per container.

### Dead jobs

1. Read the failures. The backup container has a read-only role:

   ```sh
   docker exec keelson-backup sh -c 'psql "$DATABASE_URL" -c "SELECT kind, attempts, last_error, updated_at FROM jobs WHERE status = '"'"'dead'"'"' ORDER BY updated_at DESC LIMIT 20"'
   ```

2. Find the cause in `last_error` and in the error trace of the job kind. Error traces are always kept. A `permanent` kind is a payload that cannot work. Other kinds usually point to a provider: a webhook receiver or the model API.
3. Fix the cause first. Then decide with the owner whether to requeue the jobs. A requeue runs the side effect again.

### Oldest job waits

1. Check that the job workers run. In the logs of `keelson-web-*`, look for `job worker` and `job reaper` errors, and for `job queue` lines.
2. Check the database. A long lock wait stops the claim. The db logs each lock wait over 1 s: `docker logs --since 30m platform-db 2>&1 | grep -E "still waiting|duration:"`.
3. Find the slow kind. Split the job span duration by `app_job_kind`. A kind that runs longer than the poll interval holds the queue. Restart the app with the `deploy` workflow only after you know the cause.

### App unreachable

1. Check from outside: `curl -sS -o /dev/null -w '%{http_code}\n' https://<app host>/up`. A 5xx from Cloudflare (520 to 526) points to the origin. A 503 from the app points to the database or a drain.
2. Check the server: `tailscale ping prod-1`. No answer means the server or its network is down. Look in the Hetzner console.
3. Check the containers: `docker ps --filter label=service=keelson` and `docker logs --tail 100` of the web container. If the server is lost, follow "Replace the host" in docs/deploy.md.

### Collector rules

1. Check the collector: `docker logs --tail 100 platform-otel`. It logs warnings and errors only. It is shared by every app on the server.
2. Check the backend: its status page, and the token in `OTEL_BACKEND_TOKEN`. An export failure with 401 or 403 is the token.
3. For memory refusals, read `docker stats --no-stream platform-otel`. Raise its memory option in the platform config of the infra repo, or lower the input, then reboot it from there.

## Limits

- The app rules and the first five pipeline rules need the export path to the backend. When the backend is down, they cannot fire. The "Collector silent" rule and UptimeRobot cover that case.
- `aggregation_cardinality_limit` in the `span_metrics` connector stops a new series when the limit is reached. Look for the `otel.metric.overflow` attribute in the backend if a route is missing from the span metrics.

## Redaction

The `redaction` processor masks values that look like bearer tokens or `sk-` API keys in traces and logs. It keeps all attribute keys. The app already never logs tokens, bodies or query strings. The processor is the second lock.
