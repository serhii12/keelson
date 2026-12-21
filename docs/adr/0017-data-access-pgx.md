# 0017. Data access: pgx and hand-written SQL, no ORM

Status: Accepted
Date: 2026-12-20

## Context

Every store must set the tenant inside its transaction for Row-Level Security (ADR 0006). The job queue needs `FOR UPDATE SKIP LOCKED` (ADR 0007). The tracer must record the SQL template and never the bind values (ADR 0008). Stores must turn a unique violation into their own error. A reviewer must see the tenant filter in each query.

## Decision

- Use `github.com/jackc/pgx/v5` directly: `pgxpool` for the pool, `pgx.BeginFunc` for transactions, `pgconn.PgError` for error codes and `QueryTracer` for spans.
- Write SQL by hand as `const` strings in `business/domain/*/stores/*db`. Every value is a `$n` placeholder. Only allowlisted column names are formatted into a query.
- Stores take the small `sqldb.Querier` port, so the same store runs on the pool, a request transaction or a savepoint.
- No ORM, no query builder and no code generator.
- No SQL in `app/domain`. depguard bans the pgx packages there and forbidigo bans `Exec`, `Query`, `QueryRow` and `Begin` on the pool, on a transaction and on `sqldb.Querier`, and `Acquire`, `tx.Conn()` and every connection method. The app layer names them `sqldb.Pool` and `sqldb.Tx`.

## Consequences

- SQL is reviewed as text, with its tenant filter in view.
- A store maps each driver error to its domain error, for example `sqldb.Duplicate(err, userbus.ErrExists)`.
- Scanning is written by hand. A new column changes the query and the scan function together.
- Tests run every query against a real Postgres database.

## Alternatives

- `database/sql` with sqlx, as ardanlabs/service does. Rejected: `database/sql` hides the pgx types this repo uses, such as `pgx.BeginFunc`, `pgconn.PgError` and the pgx tracer. pgx already scans rows into structs with `pgx.CollectRows` and `pgx.RowToStructByName`, which is the main thing sqlx adds.
- sqlc, which generates typed Go from SQL files. Not now: it adds a generator step and generated code for a small number of queries. Look at it again when the stores have so many queries that hand-written scan functions cause defects in review.
- GORM or ent. Rejected: they build the SQL, so the tenant filter and the locking are not visible in review, and they bring their own schema and migration model. Migrations here are forward-only SQL files (`business/sdk/migrate`).

## Sources

- https://github.com/jackc/pgx
- https://pkg.go.dev/github.com/jackc/pgx/v5#RowToStructByName
- https://github.com/jmoiron/sqlx
- https://docs.sqlc.dev/
- https://gorm.io/docs/
- https://entgo.io/docs/getting-started
