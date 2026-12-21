# Architecture

This document shows how a request moves through the app, where code lives, and how tenants stay apart.

## A request, step by step

The example is `POST /api/v1/projects` from the browser with a session cookie.

```mermaid
sequenceDiagram
    autonumber
    participant B as Browser
    participant W as Outer wrappers
    participant A as App middleware
    participant R as Route middleware
    participant H as projectapp handler
    participant BUS as projectbus
    participant DB as Postgres

    B->>W: POST /api/v1/projects, cookie, X-CSRF-Protection: 1, Idempotency-Key
    Note over W: Observe (root span, wide event, canonical log line), SecureHeaders, CORS, MaxBody, CrossOriginProtection
    W->>A: request
    Note over A: Errors, Panics, Deadline, Audit, RateLimit by IP, Features
    A->>R: request
    R->>DB: look up session by token hash, check membership
    Note over R: Authenticate gives the Principal with TenantID
    Note over R: Authorize checks the projects:write scope
    Note over R: RateLimit by tenant and user
    R->>DB: BEGIN, set_config('app.tenant_id', principal tenant, true)
    Note over R: Idempotency claims the key row in the same transaction
    R->>H: ctx with Principal and Tx
    H->>H: strict JSON decode, Validate, collect field errors
    H->>BUS: Create(ctx, tenantID, NewProject) through projectotel and projectaudit
    BUS->>DB: INSERT INTO projects (RLS WITH CHECK)
    H->>DB: jobs.Enqueue on the same Tx
    H-->>R: web.JSON 201 with ETag and Location
    R->>DB: store the response for the key, COMMIT
    R-->>A: response
    Note over A: Errors turns every 5xx into the generic problem body
    Note over A: the root span gets the wide event attributes
    A-->>B: 201 Created
```

If the handler returns an error response, or the commit fails, `mid.Transaction` rolls back. The project row, the audit row, the job and the idempotency key all go away together. `Test_FailedWriteLeavesNoAuditOrJob` proves it with a commit that fails.

### Route table

All routes are registered from `app/sdk/mux/mux.go`. Each domain package registers its own routes in its `Routes` function.

| Route | Access | Notes |
|---|---|---|
| `GET /up`, `GET /livez`, `GET /version.json` | public | No middleware. Used by kamal-proxy and the deploy check. |
| `GET /auth/login`, `GET /auth/callback` | public | Tighter sign-in rate limit. |
| `POST /auth/logout` | session | |
| `GET /api/v1/me` | session or bearer | |
| `PUT /api/v1/me/tenant` | session | Switches the active tenant after a membership check. |
| `GET`, `POST /api/v1/projects` | session or bearer | Scopes `projects:read`, `projects:write`. POST takes `Idempotency-Key`. |
| `GET`, `PATCH`, `DELETE /api/v1/projects/{id}` | session or bearer | PATCH needs `If-Match`. |
| `GET`, `POST /api/v1/agent-runs` | session or bearer | Scope `agents:run`. POST takes `Idempotency-Key`, an optional screen `context`, and returns 202. 503 when `LLM_PROVIDER=none`. |
| `GET /api/v1/agent-runs/{id}` | session or bearer | Status, output, steps (no content), approvals, token usage. |
| `POST /api/v1/agent-runs/{id}/approvals`, `POST /api/v1/agent-runs/{id}/cancel` | session or bearer | 409 when the run is not waiting or already finished. Both write an audit row. |
| `GET /api/v1/agent-runs/{id}/events` | session or bearer | Server-sent run events. Each connection opens with `run.snapshot`. `Last-Event-ID` resumes after the last stored step. |
| `POST /api/v1/agent-runs/{id}/feedback` | session or bearer | Rating up or down with an optional correction. 503 when `LLM_PROVIDER=none`. |
| `GET`, `PUT`, `DELETE /api/v1/agent-memory[/{name}]` | session or bearer | Scope `agents:run`. The caller's own notes for agent runs. At most 50 notes of 500 characters. |
| `GET /api/v1/activity` | session or bearer | Scope `activity:read`. Audit events, newest first. A member sees their own; a tenant admin sees all. |
| `GET`, `POST /api/v1/webhook-subscriptions`, `DELETE /api/v1/webhook-subscriptions/{id}` | session or bearer | Scope `webhooks:manage`, tenant admins only. The secret is shown once on create. |
| `POST /mcp` | bearer, audience `<PUBLIC_ORIGIN>/mcp` | The MCP server. Other methods get 405. See docs/adr/0015-mcp-server.md. |
| `GET /.well-known/oauth-protected-resource` (and `/mcp` path form) | public | RFC 9728 metadata for the MCP server. |
| `POST /hooks/demo` | HMAC signature | Only when `WEBHOOK_SECRET` is set. |
| `/api/`, `/auth/`, `/hooks/`, `/debug/` other paths | public | 404 problem JSON, never HTML. |
| `/` | public | The SPA. `index.html` for unknown paths. `/assets/` cached for one year. |

## Layers

```
api/services/app      main, config, wiring
api/frontends/web     the React app, embedded into the binary (package webui)
  app/                HTTP: domain/*app handlers, sdk/mid, sdk/errs, sdk/auth, sdk/mux, sdk/spa, sdk/debug
    business/         domain/*bus with Storer ports, stores/*db adapters, extensions/*
                      domain/agentbus/runner (one agent turn per job), agentbus/agents/*
                      sdk/sqldb, migrate, jobs, page, order, idem, agent (the tool loop parts)
      foundation/     web, logger, otel, secret, config, safehttp, webhook, fakeidp,
                      llm (openaicompat and anthropic model adapters)
zarf/                 compose (local Postgres and fakeidp), otel (alert rules; the collector
                      and Postgres are the server's shared platform-otel and platform-db)
```

A layer imports only the layers below it. depguard enforces this.

- `foundation` knows nothing about projects or tenants.
- `business` knows the domain rules. It does not know HTTP.
- `app` converts HTTP to business calls and business errors to problem JSON. It writes no SQL.

## Multi-tenancy

### Model

- A tenant is the unit of isolation: a team, a company or a vendor.
- `users` are global. A user is one issuer and subject pair.
- `memberships` link a user to a tenant with a role: `owner`, `admin` or `member`.
- A session stores the active tenant. `PUT /api/v1/me/tenant` switches it.
- A bearer token picks the tenant with the `org_id` claim. Without the claim, a user with one membership uses it. The membership must exist in both cases.

### How a query stays inside one tenant

1. `mid.Authenticate` builds the `Principal` from the session or token. The tenant comes only from there.
2. `mid.Transaction` opens a transaction and sets `app.tenant_id` local to it.
3. The store query filters by `tenant_id`.
4. RLS on the table also filters by `app.tenant_id`. RLS is enabled and forced, and the app role cannot bypass it. The app role owns no table, so it cannot turn RLS off. The `keelson_owner` role owns the schema and only migrations use it.

If step 3 is missing, step 4 still holds. If no tenant is set, the policy sees NULL and returns no rows.

Today `projects`, `idempotency_keys`, `agent_runs`, `agent_messages` and `agent_approvals` have RLS. The other tables do not, for these reasons:

- `tenants`, `users`, `sessions`, `login_states` and `memberships` are read before a tenant is known.
- The job worker reads `jobs` across tenants. Each job handler opens its own tenant transaction.
- `audit_events` and `webhook_events` are written by platform code. Stores filter them by `tenant_id` where they have one.

A store query with no `tenant_id` filter has a `// tenant:exempt <reason>` comment on the line before it.

### Moving a large tenant to its own database

The pool model fits until one tenant is much larger than the rest. The escape hatch is a routing table:

| tenant_id | database |
|---|---|
| default | the shared pool |
| `<big tenant>` | its own database |

The pool lookup moves from one `*pgxpool.Pool` to a lookup by tenant. The schema, RLS and code stay the same. Move a tenant only when its load hurts others.

Notion runs 480 logical shards on 32 databases, keyed by workspace. Slack moved off workspace sharding because very large workspaces made hot shards. Citus can isolate a large tenant on its own node. These cases show that a per-tenant move must be possible, and that sharding everything early is not needed.

### Marketplaces and multi-vendor apps

In a marketplace, each vendor is a tenant.

- Vendor data (products, orders for that vendor, payouts) has the vendor's `tenant_id`.
- A buyer is a user. A buyer with no vendor role has no tenant membership for vendor data.
- A cart with items from many vendors becomes one buyer order plus one vendor order per vendor. Each vendor order has that vendor's `tenant_id`.
- The buyer order is platform data. Platform staff and the buyer read it through routes that check the buyer's user id.
- Payments use Stripe Connect separate charges and transfers. The platform charges the buyer once. Then it creates one transfer per vendor order to that vendor's connected account.
- Vendure uses the same split into seller orders.

A vendor can never read another vendor's orders, because the vendor order rows are in RLS tables keyed by `tenant_id`.

## Ports and adapters

A port is a small interface that the business layer owns. An adapter implements it.

| Port | Package | Adapter today | Later adapters |
|---|---|---|---|
| `projectbus.Storer` | `business/domain/projectbus` | `stores/projectdb` (Postgres) | none planned |
| `userbus.Storer`, `sessionbus.Storer`, `auditbus.Storer` | `business/domain/*bus` | `stores/*db` (Postgres) | none planned |
| `blob.Store` | future | none | S3 API subset (R2, Hetzner Object Storage) |
| `agent.Model` | `business/sdk/agent` | `foundation/llm/openaicompat`, `foundation/llm/anthropic` (net/http, no SDK) | none planned |
| `agentbus.Storer` | `business/domain/agentbus` | `stores/agentdb` (Postgres) | none planned |

Rules for ports:

- A port has only the methods that the business layer calls.
- Every `Storer` method takes the tenant id.
- When a port gets a second adapter, add a contract test suite for it and run it against both adapters.
- The job queue is not a port. It stays on Postgres.

## Business extensions

`projectbus.New(store, exts...)` wraps the business in extensions. Each extension implements `projectbus.ExtBusiness` and calls the next layer.

- `extensions/projectotel` starts one span per business call.
- `extensions/projectaudit` writes an audit row after a delete. It gets an `auditbus` on the request transaction, so the row commits or rolls back with the delete.

Put work that wraps every call of a domain, such as tracing or audit, in an extension. Do not put it in the handler.

## Agent runs

An agent run is background work. See ADR 0013.

1. `POST /api/v1/agent-runs` stores the run and the first user message, and enqueues an `agent.turn` job, in the request transaction.
2. The worker runs one turn per job. It reads the stored messages in a tenant transaction and sets the run to `running`.
3. It calls the model outside any transaction.
4. In a second tenant transaction it stores the answer and runs each tool call in a savepoint. Then it enqueues the next turn, or sets `done`, `failed` or `waiting_approval`.
5. An approval or a denial enqueues the next turn. That turn runs the approved tool first.

The tools are registry actions (ADR 0014). Each call runs as an `action.Caller` with the run's tenant and user, the agent actor kind and the run id, and the scopes that the user and the agent both hold. The model never supplies a tenant id. An action with high stakes that is not reversible waits for a person to approve the call. Before each turn, the worker checks the tenant's monthly token budget in `agent_budgets`.

## Sort order

A client sends a public sort name, for example `-name`. The app maps public names to business fields with `order.Parse`. The store maps business fields to columns. A client value never reaches SQL.

## The map

`make map` prints every exported interface and its doc sentence. This is the human view of the system. Read the map first, then open the implementation only where you need it.

The map is only as good as the doc sentences. Keep one short sentence on each interface and each exported type. Keep implementations nearly free of comments.
