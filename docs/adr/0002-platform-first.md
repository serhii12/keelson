# 0002. Platform first: the Go standard library before libraries

Status: Accepted
Date: 2026-12-20

## Context

Agents add a library when the platform already has the feature. Each library adds updates, CVEs and code to read. Go 1.21 to 1.27 added most of what web services used to import.

## Decision

We use the standard library feature when one exists. The table in docs/rules/layers.md lists the replacements.

| Feature | Go version |
|---|---|
| ServeMux method and wildcard patterns | 1.22 |
| `log/slog` | 1.21 |
| `slog.NewMultiHandler`, `errors.AsType`, `new(expr)` | 1.26 |
| `uuid` package with `NewV7`, `encoding/json/v2`, `synctest.Sleep` | 1.27 |
| `http.CrossOriginProtection`, `sync.WaitGroup.Go`, container-aware `GOMAXPROCS`, `testing/synctest` GA | 1.25 |
| `crypto/rand.Text`, `os.Root`, `testing.B.Loop` | 1.24 |

In Go 1.27, `encoding/json` runs on the v2 engine, but the v1 API keeps v1 behavior and accepts duplicate member names. Request bodies use `encoding/json/v2` for strict decoding.

The direct dependencies are:

- `github.com/jackc/pgx/v5` v5.13.0
- `github.com/coreos/go-oidc/v3` v3.22.0
- `golang.org/x/oauth2` v0.38.0
- `go.opentelemetry.io/otel` v1.48.0, with the SDK and the OTLP HTTP trace exporter
- `golang.org/x/time` v0.16.0

There is no UUID library, router, assertion library or config library.

Every direct dependency has a line with a reason in `deps.allow`. A new one needs a new ADR.

## Consequences

- The dependency list stays short enough to read in one minute.
- Go 1.27 is the minimum version.
- `encoding/json/v2` is new, so error messages from it can change between Go releases. Tests check status codes and field names, not message text.

## Alternatives

- chi or gorilla/mux. Rejected: ServeMux patterns cover our routes.
- google/uuid. Rejected: the standard `uuid` package has `NewV7`.
- testify. Rejected: `testing` is enough, and one style is easier for agents.

## Sources

- https://go.dev/doc/go1.21
- https://go.dev/doc/go1.22
- https://go.dev/doc/go1.24
- https://go.dev/doc/go1.25
- https://go.dev/doc/go1.26
- https://go.dev/doc/go1.27
