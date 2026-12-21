# 0018. One binary CLI, doctor, zero-help setup and a backend-only strip

Status: Accepted
Date: 2026-12-20

## Context

Agents and people pick the tool that installs and runs on the first try. Before this ADR the repo had a separate `api/tooling/admin` command for migrations, five manual quick-start steps, no health report for a dev machine, and no way to drop the web app. `app --help` was the only help, and `app help` started the server.

## Decision

- The service binary has subcommands on `flag.FlagSet`: `serve` (the default, so the image entrypoint and Kamal do not change), `migrate`, `seed`, `doctor`, `routes`, `actions`, `call`, `openapi`, `version` and `help`. `api/tooling/admin` is gone.
- The command table in `api/services/app/cli.go` generates `help` and `help --json`. An unknown command prints the usage error and exits 2. Only `serve`, or no command, starts the server.
- Exit codes: 0 ok, 1 failure, 2 usage error, 3 not ready. An error on stderr has the `code` and `hint` that the HTTP problem body uses. Nothing prompts.
- `app call` and `app actions --remote` reach a running app through the MCP endpoint. The token comes from `APP_TOKEN` only, never a flag. A call that needs confirmation fails unless `--yes` is set. `--dry-run` sets `dryRun` in `_meta`, and the server runs every check that needs no data and runs nothing.
- `app doctor` reports each check with a status, a message and a fix line. It names settings, never values.
- `make setup` runs `scripts/setup.sh`. Every step checks before it acts. It uses Postgres on `PGHOST:PGPORT` when one answers, else Docker Compose.
- Dev tools are `tool` directives in `go.mod` (`govulncheck`, `oasdiff`), run with `go tool`. golangci-lint stays a pinned binary, because its module graph would move the app's dependency versions.
- The service serves `/llms.txt`, `/actions.md` and `/openapi.json`, built at startup from the registry and the contract. API and MCP responses carry `Link: </llms.txt>; rel="describedby"`, as llms.txt v2.1 describes.
- `scripts/strip-frontend.sh` turns the repo into a backend-only service. A nil `mux.Config.Dist` registers no web app route. The CI `backend-only` job runs the strip on a copy and then `make check`, so the path cannot rot.

## Consequences

- No new direct dependency. The two tool directives add indirect modules to `go.sum`. They are not linked into the binary.
- The default list of `routes`, `actions` and `help` needs no database and no network.
- `app call` acts as an agent principal, because every MCP client is one. The audit trail shows `actor_kind = agent` for CLI writes.

## Alternatives

- cobra or urfave/cli. Rejected: `flag.FlagSet` covers ten commands, and a generated help needs only the command table.
- A separate product CLI binary. Rejected: two binaries drift, and the registry is already in the service binary.
- A build tag for backend only. Rejected: dead TypeScript would stay in the tree, and agents read it.

## Sources

- https://go.dev/doc/modules/managing-dependencies#tools
- https://llmstxt.org/
- https://modelcontextprotocol.io/specification/2026-07-28
