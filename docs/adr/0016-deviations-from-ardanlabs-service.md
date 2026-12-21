# 0016. Deviations from ardanlabs/service

Status: Accepted
Date: 2026-12-20

## Context

ADR 0001 takes the layering of ardanlabs/service. Agents that know that repo expect its other conventions too. Where this repo does something else, an agent copies the wrong pattern unless the difference and its reason are written down. ADR 0001 lists the security gaps we fixed. This ADR lists the other differences.

## Decision

Each row says what ardanlabs/service does, what this repo does, and why.

| Topic | ardanlabs/service | This repo | Why |
|---|---|---|---|
| Services and build tags | Several services. Build tags pick a route set. | One service, `api/services/app`. No build tags. | One binary serves the API, sign-in, jobs and the web app (ADR 0009). |
| Route binding | Each domain has a `RouteAdder`. `main` passes the adders to the mux. | `mux.WebAPI(cfg)` binds every route. Each `*app` package has `Routes(app, cfg)`. | One file holds the global middleware order and the route list, so a test can walk them. |
| Storage models | Each store has its own DB model and `toDB`/`toBus` converters. | Stores scan into the business model with a `scan` function. A store has a row type only when the stored shape differs, for example `agentdb.messageRow` for message JSON. | pgx scans into typed fields with no struct tags. A copy of every model adds code with no check. |
| Transactions in the business layer | `NewWithTx` rebuilds a business value on a transaction from the context. | The app layer builds the business value per request on `mid.GetTx`. Stores take `sqldb.Querier`. | Row-Level Security needs `set_config` inside the transaction (ADR 0005, ADR 0006), so every request already has one. |
| Follow-up work | `business/sdk/delegate` calls other domains in process. | A job row in the same transaction as the write (ADR 0007). | The job survives a crash and a retry has a record. |
| Paging | Offset paging and `query.Result` with a total. | Keyset paging with an opaque cursor and `has_more`, no total. | Offsets skip or repeat rows when rows change between pages. A count is a full scan per page. |
| Extension order | The first extension is the outermost. | The same, since 20 Dec 2026. `TestFirstExtensionIsOutermost` checks it. | Middleware in `foundation/web` uses the same order, so there is one rule. |
| Data access | sqlx on `database/sql`. | pgx v5 directly (ADR 0017). | Typed Postgres errors, a per-query tracer and `BeginFunc` for tenant transactions. |
| API test layout | One test package per domain, table tests with `ExpResp` and `CmpFunc`, seed functions per table. | All HTTP tests in `api/services/app/tests`. Each test signs up its own users with `env.SignUp`. Subtests are named `<action>-<status>`. No table type with `CmpFunc`. | One package shares the helpers and one in-process app per test. A test reads top to bottom with its own data, so a reader needs no seed file. |
| go-cmp | Used to compare responses. | Not used. Tests compare fields with plain `if` statements. | One less dependency. A field compare names the field in the failure. |
| Business tests | A `*bus_test.go` beside each business package. | HTTP tests first. A business package has a test only where it has logic that HTTP cannot reach, for example `TestConcurrentFirstSignInsMakeOneUser` and the runner tests. | A test must be able to find a real defect (docs/testing.md). |
| Test database | A Postgres container per test run, with a seed step. | `dbtest.New` makes a fresh database per test on the server in `TEST_DATABASE_URL`. An owner role migrates it, and the test gets an app role with DML only. | Tests run in parallel, each on its own database, and RLS applies as in production. |
| Module copy | Vendored modules and a `gonew` copy step. | Modules are not vendored. CI runs `go mod verify` and `go mod tidy -diff`. | The module proxy and `go.sum` verify the downloads. A vendor folder adds review noise. |

## Consequences

- An agent that follows ardanlabs/service docs must read this table first. docs/rules/layers.md links it from "Layers".
- A new deviation needs a new row here, with its reason.

## Alternatives

- Follow ardanlabs/service in every detail. Rejected: some of its choices do not fit one service with Row-Level Security and a Postgres job queue.
- Write no record. Rejected: agents copy the pattern they know, not the one in this repo.

## Sources

- https://github.com/ardanlabs/service
- docs/adr/0001-layered-service-layout.md
