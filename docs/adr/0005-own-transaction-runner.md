# 0005. Own tenant transaction runner

Status: Accepted
Date: 2026-12-20

## Context

Row-Level Security needs `app.tenant_id` set in the same transaction as the query. A forgotten `set_config` means a query that sees nothing or, with a superuser role, everything.

## Decision

`sqldb.InTenantTx` runs `pgx.BeginFunc` and calls `set_config('app.tenant_id', $1, true)` first. The `true` makes the setting local to the transaction, so it cannot leak to the next user of the pooled connection.

`mid.Transaction` is the only caller on the request path. It takes the tenant from the verified principal, puts the transaction in the context, and commits only when the handler returns a success response. Handlers get the transaction with `mid.GetTx`.

## Consequences

- Transaction boundaries stay out of business logic.
- There are no nested transactions or savepoints.
- A route without `mid.Transaction` that calls `mid.GetTx` gets a 500, which a test finds at once.

## Alternatives

- avito-tech/go-transaction-manager v2.0.5. Rejected for now: no after-begin hook for `set_config`, and the transaction travels by context in a way that hides it. Reconsider if we need nested savepoints.
- The UpdateFn pattern from Three Dots Labs. We follow its main point, which is to keep transaction boundaries out of logic.

## Sources

- https://github.com/avito-tech/go-transaction-manager
- https://threedots.tech/post/database-transactions-in-go/
- https://pkg.go.dev/github.com/jackc/pgx/v5#BeginFunc
