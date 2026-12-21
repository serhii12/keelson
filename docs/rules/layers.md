# Layer and dependency rules

Where code goes, what the platform gives, and how a dependency gets in.

## Layers

The import direction is app -> business -> foundation.

| Layer | Path | Holds | Must not import |
|---|---|---|---|
| foundation | `foundation/` | Code with no business meaning: web, logger, otel, secret, config, safehttp, webhook, fakeidp, llm | business, app |
| business | `business/` | Domain packages (`domain/*bus`), their `Storer` ports, Postgres adapters (`stores/*db`), and `sdk/` | app, `net/http` |
| app | `app/` | HTTP handlers (`domain/*app`) and `sdk/` (mid, errs, auth, mux, spa, debug, apitest) | `api/` |
| api | `api/services/app`, `api/tooling`, `api/frontends/web` | `main`, config, tools, the React app | nothing below is restricted |

- Put a new domain in `business/domain/<name>bus` with a `Storer` interface.
- Put its Postgres adapter in `business/domain/<name>bus/stores/<name>db`.
- Put work that wraps every business call, such as tracing or audit, in `business/domain/<name>bus/extensions/<name><kind>`. The first extension in `New` is the outermost.
- Put its HTTP layer in `app/domain/<name>app`.
- Do not write SQL in the app layer. Data access is pgx with hand-written SQL in stores (docs/adr/0017-data-access-pgx.md).
- Before you copy a pattern from ardanlabs/service, read docs/adr/0016-deviations-from-ardanlabs-service.md.

Enforcer: depguard rules in `.golangci.yml` for foundation and business. A wrong import fails `make lint`. In `app/domain`, depguard bans the pgx packages and forbidigo bans `Exec`, `Query`, `QueryRow` and `Begin` on the pool, on a transaction and on `sqldb.Querier`, and `Acquire`, `tx.Conn()` and every connection method, so SQL there fails `make lint`. `Test_NolintCannotSilenceTheBans` fails on a `nolint` for forbidigo or depguard outside its two listed files. Name the pool `sqldb.Pool` and a transaction `sqldb.Tx`. The app to api direction: review only.

## Platform first

Before you add a dependency, name the platform feature that it replaces. Then say why that feature is not sufficient. Put both in the ADR for the dependency.

| Need | Use this | Go version | Do not add |
|---|---|---|---|
| Routing | `net/http` ServeMux method and wildcard patterns | 1.22 | chi, gorilla/mux, gin, echo |
| Logging | `log/slog`, `slog.NewMultiHandler` | 1.21, 1.26 | logrus, zap, zerolog |
| Typed error checks | `errors.AsType` | 1.26 | helper packages |
| UUIDs | `uuid` standard package, `uuid.NewV7` | 1.27 | google/uuid, gofrs/uuid |
| Cross-origin protection | `http.CrossOriginProtection` | 1.25 | gorilla/csrf |
| Strict JSON | `encoding/json/v2` | 1.27 | jsoniter, other JSON libraries |
| Goroutine groups | `sync.WaitGroup.Go` | 1.25 | helper packages |
| Random tokens | `crypto/rand.Text` | 1.24 | token libraries |
| File access inside a folder | `os.Root` | 1.24 | path-cleaning helpers |
| Time in tests | `testing/synctest` | 1.25 | `time.Sleep` in tests |
| Benchmarks | `testing.B.Loop` | 1.24 | manual `b.N` loops |
| Pointer to a value | `new(expr)` | 1.26 | pointer helper packages |
| CPU limit in containers | container-aware `GOMAXPROCS` | 1.25 | automaxprocs |
| Assertions | `testing` | all | testify, gomega, ginkgo |
| Config | env vars into a typed struct (`foundation/config`) | all | viper, envconfig |
| CLI | `flag.FlagSet` per subcommand of the service binary (`api/services/app/cli.go`) | all | cobra, urfave/cli, kingpin |

The `encoding/json` v1 API keeps v1 behavior and accepts duplicate member names. Use `encoding/json/v2` for request bodies.

<!-- web:start -->
In the browser, use `fetch`, `Intl`, `<dialog>`, `FormData`, `structuredClone` and `crypto.randomUUID`. Do not add a date, HTTP, UUID, deep-clone, modal or form-state library for simple cases.
<!-- web:end -->

Enforcer: depguard in `.golangci.yml` bans the routers, loggers, UUID, JSON, CSRF, CLI and assertion packages in the last column. forbidigo bans `time.Sleep` in tests. The other rows: review only.

## Dependencies

- Every direct Go dependency and every direct npm dependency has one line in `deps.allow`.
- The line format is `<module> <reason>`.
- A new direct dependency needs a new ADR in `docs/adr/` and a line in `deps.allow`.
- Do not add an indirect dependency to `deps.allow`.
- Remove the line when you remove the dependency.

Enforcer: `scripts/deps-check.sh` runs in `make check` and in the CI `go-vet` job. It fails when a direct dependency in `go.mod` or the web app's `package.json` has no line, or when a line names a dependency that is no longer used. ADR presence: review only.
