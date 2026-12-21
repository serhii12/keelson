# 0014. Action registry: define each capability once

Status: Accepted
Date: 2026-12-20

## Context

The app has many doors to the same work: HTTP routes, agent tools, and soon an MCP server and a CLI. Before this ADR, the project list, get and rename lived twice: once in `projectapp` and once as hand-written tools in the example agent. The two copies drifted. The agent rename skipped the project audit, its tool schema was written by hand, and its approval was a boolean on the tool. With six doors, six copies drift six ways.

## Decision

- `business/sdk/action` holds the registry. One `action.Action[In, Out]` is one capability: a `verb_noun` name, a title, a description of 250 characters or less, a toolset, a scope, a `Class`, a `Risk`, an optional feature flag and a `Run` function.
- The JSON Schemas for input and output come from the Go types. Each object has `additionalProperties: false`. The root is a plain object. Constraints come from the `schema` struct tag, descriptions from the `doc` tag.
- `Class` is one of `read`, `read_external`, `create`, `update`, `delete` and `send_external`. It sets the four MCP hints (`readOnly`, `destructive`, `idempotent`, `openWorld`), so no door sets them by hand.
- `Risk` is stakes (low or high) and reversibility. An agent call to a high-stakes action that is not reversible waits for a person. This replaces the per-tool approval flag.
- Every door uses the same order: strict decode, validation, scope check, run. An unknown argument fails before any backend call, and the error names the key and lists the allowed keys.
- `action.Error` carries a stable snake_case code, a message and a hint that names the next step. HTTP maps it to an RFC 9457 problem with `code` and `hint`. Agent tool results carry the same fields.
- `action.NewRegistry` refuses a definition that a model or a client would misread: a bad name, a verb that does not match the class, a long description, a string argument without `maxLength`, a `limit` without `maximum`, or an argument that looks like a secret.
- The HTTP door (`app/sdk/actionhttp`) binds the request to the input and shapes the output. Paths, status codes and the OpenAPI contract stay the same.
- An agent definition lists action names and its own `Scopes`. A tool is offered and runs only when the user and the agent both hold its scope. The runner sets the actor kind to `agent` and the agent run id on every call, so audit rows tell a person from an agent.
- A write from an agent uses the idempotency key `run_id:tool_call_id`.
- `Test_ActionParity` fails when a write route has no action, an action has no route, or an agent lists a tool that is not an action. Write routes that no tool may run are listed with a reason in the test.

## Consequences

- No new direct dependency. `deps.allow` does not change.
- A new capability is one action and one line in `mux.Registry`. Its HTTP route is a bind function and a respond function.
- The agent rename now runs `update_project`, which goes through the project audit like the HTTP route.
- The example agent can now delete a project. The delete waits for a person to approve it.
- The MCP and CLI doors read the registry. They do not define tools of their own.

## Sources

- Builder.io, "Agent-native architecture": https://www.builder.io/blog/agent-native-architecture
- Anthropic, "Writing effective tools for agents": https://www.anthropic.com/engineering/writing-tools-for-agents
- Notion, "Notion's hosted MCP server: an inside look": https://www.notion.com/blog/notions-hosted-mcp-server-an-inside-look
- RFC 8693, OAuth 2.0 Token Exchange, the `act` claim: https://www.rfc-editor.org/rfc/rfc8693
- RFC 9457, Problem Details for HTTP APIs: https://www.rfc-editor.org/rfc/rfc9457
