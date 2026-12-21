# Architecture decision records

One file per decision. A stack change needs a new record. A record that a later one replaces keeps its file and says so in its status.

| Record | Decision |
|---|---|
| [0001](0001-layered-service-layout.md) | Layered service layout |
| [0002](0002-platform-first.md) | Platform first: the Go standard library before libraries |
| [0003](0003-openapi-contract.md) | OpenAPI 3.1 as the API contract |
| [0004](0004-spa-over-rsc.md) | React single-page app embedded in the Go binary |
| [0005](0005-own-transaction-runner.md) | Own tenant transaction runner |
| [0006](0006-pool-tenancy-rls.md) | Pool model tenancy with Row-Level Security |
| [0007](0007-postgres-job-queue.md) | Postgres job queue |
| [0008](0008-one-telemetry-stream.md) | One telemetry stream: a wide event per request |
| [0009](0009-slipway-kamal-deploy.md) | Deploy with Slipway: Kamal on one Hetzner server |
| [0010](0010-host-cookie-prefix.md) | Session cookies use the `__Host-` prefix |
| [0011](0011-lint-config.md) | Lint configuration |
| [0012](0012-own-ports.md) | Small own ports in place of portability layers |
| [0013](0013-agent-runner.md) | Agent runner: a hand-written loop on the job queue |
| [0014](0014-action-registry.md) | Action registry: define each capability once |
| [0015](0015-mcp-server.md) | MCP server: stateless, hand-written, fed by the registry |
| [0016](0016-deviations-from-ardanlabs-service.md) | Deviations from ardanlabs/service |
| [0017](0017-data-access-pgx.md) | Data access: pgx and hand-written SQL, no ORM |
| [0018](0018-one-binary-cli-and-setup.md) | One binary CLI, doctor, zero-help setup and a backend-only strip |
| [0019](0019-rls-scopes.md) | Row-Level Security on every tenant table, with three scopes |
