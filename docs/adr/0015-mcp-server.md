# 0015. MCP server: stateless, hand-written, fed by the registry

Status: Accepted
Date: 2026-12-20

## Context

Agents outside the app need a door that their clients already speak. MCP is that door. The current revision, 2026-07-28, is stateless: no `initialize` handshake, no `Mcp-Session-Id` and no GET stream. Each request is one POST with the version in a header and in `params._meta`. Many clients still speak 2025-11-25 and start with `initialize`.

The action registry (ADR 0014) already holds every capability with its schemas, scope, class, risk, toolset and feature flag. An MCP server that defines its own tools would drift from the HTTP routes and the agent tools.

A model reads every tool definition before its first call, so the list costs tokens on every turn. The server keeps these budgets: 25 tools in the default list, a list under 6,000 tokens, descriptions of 250 characters or less, all 4 hints set, strict flat schemas, results cut at 20,000 tokens, and instructions under 2,048 characters that name only visible tools.

## Decision

- `app/domain/mcpapp` serves `POST /mcp`. It implements Streamable HTTP for 2026-07-28 with JSON responses: `server/discover`, `tools/list` and `tools/call`. It also answers `initialize` and `ping` for 2025-11-25 and 2025-06-18 clients. One function writes the instructions for `server/discover` and for `initialize`.
- The server checks `MCP-Protocol-Version` against `params._meta`, `Mcp-Method` against the method, and `Mcp-Name` against the tool name. A mismatch is 400 with -32020. An unknown version is 400 with -32022 and the supported list. A missing `_meta` field is 400 with -32602. An unknown method is 404 with -32601. A notification is 202. GET and DELETE are 405. An `Origin` header that is not the app's origin is 403. The server mints no session id.
- Tools come only from the registry. The visible list is built per request: feature flags, then token scopes and the tenant role, then `?read_only=true`, then `?toolsets=` (`core`, `agents`, `admin`, or `all`; default `core`). The order is toolset, then name. `tools/list` and `server/discover` carry `ttlMs` 300000 and `cacheScope` `private`.
- A call to a hidden tool gets the same -32602 `Unknown tool` as a tool that does not exist. The server validates the arguments strictly before it opens a transaction.
- A tool result has a short summary in `content[0]` that names only visible tools, the data in `structuredContent`, and a JSON copy in `content[1]`. A failure has `isError: true` with a code, a hint and the allowed arguments. Internal errors stay in the logs.
- A result is capped at 20,000 tokens (bytes divided by 4). The data appears twice, so each copy gets a little under half. A read whose page is too large runs again with a smaller `limit`, so the page ends on an item boundary with `truncated: true` and a `next_cursor` that continues it. A write is never run twice; it fails with `result_too_large`.
- A destructive tool returns `input_required` with a form elicitation on the first call. The retry must bring back the signed `requestState`, which binds the tool, the canonical arguments, the user, the tenant and a 5 minute expiry, and the user's acceptance. A client that does not declare elicitation gets -32021. A legacy request (no version header, or 2025-11-25) has no such round trip, so the tool does not run: the server returns -32021 with `requiredVersion` and a hint. A client's own approval prompt is optional and a prompt-injected model can skip it, so it is not enough.
- Auth: the server is an OAuth 2.1 resource server only. It reuses the bearer validation in `app/sdk/auth` with one change: the audience must be `PUBLIC_ORIGIN + "/mcp"` (RFC 8707). A token for the REST API audience fails. A 401 carries `WWW-Authenticate: Bearer resource_metadata="<origin>/.well-known/oauth-protected-resource", scope="..."`. A token that holds no scope of this server gets 403 with `error="insufficient_scope"`. The RFC 9728 metadata is served at the root and the path form. The server never passes a token to another service.
- Every MCP caller is an agent that acts for the token's user: audit rows get actor kind `agent` and the token's client id. Each call goes through the per-account and per-client rate limits, one tenant transaction, idempotency for writes through the `Idempotency-Key` header, and the audit rows of the action itself.
- `Test_MCPGates` checks the budgets in 10 filter modes. `Test_MCPContract` calls every advertised tool in every mode with a fixture, validates `structuredContent` against `outputSchema`, sends an unknown key to a server whose pool is closed, calls every hidden tool, and runs every `readOnlyHint` tool on a database role that can only read.

## Same rules on every door

- The registry's `Feature` and `Admin` fields are checked in the action, so the HTTP routes, the agent runner and MCP refuse the same calls. MCP also hides those tools.
- The agent door and the MCP door cut pages with the same code (`Entry.CallWithin`) and the same token estimate. The caps differ on purpose: an agent tool result is capped at 8,000 tokens because the whole run must fit the agent's context budget.
- A principal from a request no longer carries an agent run id. Only the runner knows one, and it sets it on the actor.
- The webhook deliverer is the first `service` actor: a delivery that goes dead records an audit row with actor kind `service`.

## Added decisions, 20 Dec 2026

### Tool names stay verb_noun

Two naming styles are common. One uses a domain prefix (`projects.list`) and task verbs in place of CRUD verbs. The other uses `verb_noun` names with `get`, `list`, `create`, `update` and `delete`. We keep `verb_noun`: the registry derives the class and the tool hints from the verb, `NewRegistry` checks the verb against the class, and a client that maps tools to OpenAI-style function names accepts only letters, digits, `_` and `-`. Names stay `verb_noun`. A job that is not CRUD gets a domain verb or its own tool, for example `get_project_overview`.

### Result size

- `list_projects` takes `detail: "summary" | "full"`, default `summary`. A summary item has `id`, `name` and `version`, which the next calls need. `full` adds the description, the owner and the timestamps. A default page of 20 projects with 2,000-character descriptions is about 2,000 tokens. `Test_MCPDefaultPageFitsTheBudget` fails at 10,000.
- The HTTP route `GET /api/v1/projects` always asks for `full`, because the screens and scripts read every field. The REST contract does not change.
- Error hints name the tool that helps, for example `Use list_projects to find a valid id.`

### Doors

An action declares the doors that serve it: `http`, `agent` and `mcp`. The default is all three. An action that leaves a door out must give `DoorsWhy`, or `NewRegistry` refuses it. `Test_ActionParity` still fails when a write route has no action, and when an action that serves HTTP has no route. `get_project_overview` is the first agent and MCP only action: one call that replaces a list plus paging to count.

### Risk and confirmation

- An agent call waits for a person unless the action has low stakes and can be undone. High stakes always waits. Low stakes that cannot be undone waits. `TestRiskDecidesWhoApproves` covers the four cells through the runner.
- MCP asks the user to confirm the same calls: every destructive tool, and every tool whose risk needs approval. `create_webhook_subscription` (high stakes) now asks too. A legacy client cannot confirm, so these tools refuse it with -32021 and a hint to use a 2026-07-28 client or the app.
- The confirmation `requestState` carries a random nonce. The confirmed call stores the nonce in `used_nonces` on its own transaction, so a replay gets `confirmation_used`. A failed call rolls the nonce back, so the user can retry.

### Agent surface in the browser: what is not done, and why

- WebMCP (`document.modelContext`): not done. The spec is a Draft Community Group Report of the W3C Web Machine Learning Community Group, dated 18 December 2026, and is not on the W3C Standards Track. Chrome ships it as an origin trial. Chrome removed the first API name, `navigator.modelContext`, in Chrome 152, and Chrome 160 adds `waitForToolsUntil()`. The API still changes between releases, and the app already has MCP for outside agents. Revisit when a second browser ships it or Chrome ships it without a trial.
- Generative UI (an agent that picks components from a catalog, or writes UI): not done. A chat panel is out of scope for this template. The screens stay the place where people work, and the approval card stays the only place where a person decides. The app adds the agent surface without generated UI: an activity rail on the projects screen from `GET /api/v1/activity` with an agent badge, Esc to stop the run on screen, and links that start a run with the screen as context.

Sources, checked on 20 Dec 2026:
- WebMCP draft: https://webmachinelearning.github.io/webmcp/
- Chrome WebMCP updates: https://developer.chrome.com/docs/ai/webmcp/updates
- Intent to Experiment: https://groups.google.com/a/chromium.org/g/blink-dev/c/gmYffo5WOE8

## Options

| Option | For | Against |
|---|---|---|
| Hand-written handler on the standard library (chosen) | No new dependency. The registry already has schemas, hints and risk, so the server is an adapter. Per-request filtering, auth and audit live in our code either way. Every MUST in the transport is a test. | We own header checks, version negotiation, `_meta` checks, ordering, cache fields, the Origin check and the legacy `initialize`. We follow spec changes by hand. |
| `github.com/modelcontextprotocol/go-sdk` v1.9.1 | Official Tier 1 SDK, maintained with Google. Supports 2026-07-28 since v1.7.0, has a stateless mode, schema validation, cache fields and OAuth helpers. Less drift when the spec changes. | 8 direct dependencies (jwt, go-cmp, jsonschema-go, segmentio/encoding, uritemplate, x/oauth2, x/time, x/tools). Its tool model and schema generation duplicate the registry. License is mixed MIT and Apache-2.0. Its enforcement of `Mcp-Method` and `Mcp-Name` was not verified. |

Revisit when the spec adds a feature we need that the SDK has and we do not, such as `subscriptions/listen`.

## Consequences

- No new direct dependency. `deps.allow` does not change.
- A new action shows up in MCP with no MCP code. `Test_MCPContract` fails until it has a fixture.
- `APP_KEY` (32 bytes, hex) is new. It seals webhook secrets and signs the confirmation state, through two keys derived with HKDF. Production refuses the dev default.
- No `listChanged`: the list changes only with a deploy or a feature flag, and `ttlMs` is 5 minutes.

## Sources

- MCP 2026-07-28 changelog: https://modelcontextprotocol.io/specification/2026-07-28/changelog
- Streamable HTTP transport: https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http
- Tools: https://modelcontextprotocol.io/specification/2026-07-28/server/tools
- Authorization: https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization
- RFC 9728, OAuth 2.0 Protected Resource Metadata: https://www.rfc-editor.org/rfc/rfc9728
- RFC 8707, Resource Indicators for OAuth 2.0: https://www.rfc-editor.org/rfc/rfc8707
- Go SDK: https://github.com/modelcontextprotocol/go-sdk and https://pkg.go.dev/github.com/modelcontextprotocol/go-sdk/mcp
