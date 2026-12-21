# 0001. Layered service layout

Status: Accepted
Date: 2026-12-20

## Context

Agents add code where the nearest example is. Without a fixed layout, SQL moves into handlers and HTTP types move into business code. We need one layout that a linter can check.

## Decision

We use the layering of ardanlabs/service (commit 1bb579c, 16 Nov 2026).

- `foundation/` holds code with no business meaning.
- `business/` holds domain packages, their `Storer` ports and their Postgres adapters.
- `app/` holds HTTP handlers and the request middleware.
- `api/services/app` holds `main` and config.

Imports go app -> business -> foundation only. depguard enforces the direction.

We fixed these gaps in our copy of the pattern:

- No body cap, `ReadHeaderTimeout` or `MaxHeaderBytes` on the server.
- Only one error code was scrubbed. Trusted 5xx messages leaked, for example a user create error printed the whole user with its password hash.
- CORS allowed `*` by default without `Vary: Origin`.
- The debug server listened on 0.0.0.0 without timeouts.
- The query tracer put bind values into spans and logs.
- No tenancy.
- Paging had an off-by-one message, no tiebreaker in `ORDER BY`, and unescaped `LIKE` input.
- Update and delete did not check rows affected.
- `Authorize` returned 401 in place of 403 and echoed policy text.
- Sign-in allowed user enumeration.
- Test databases had 4-letter random names and a fixed postgres password.

## Consequences

- Each new domain has the same three folders: `*bus`, `*bus/stores/*db`, `*app`.
- A wrong import fails `make lint`.
- There are more files than in a flat layout.

## Alternatives

- Flat `internal/` packages. Rejected: no import rule that a linter can check.
- Hexagonal layout with generated adapters. Rejected: more code for one database.

## Sources

- https://github.com/ardanlabs/service
