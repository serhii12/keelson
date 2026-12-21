# 0013. Agent runner: a hand-written loop on the job queue

Status: Accepted
Date: 2026-12-20

This ADR replaces the LLM line of ADR 0012. The adapters do not wrap the provider SDKs. ADR 0014 changes how tools, approvals and agent scopes are defined.

## Context

The app needs agents that read and change tenant data with tools. An agent run can take minutes, can wait for a person, and must survive a deploy or a crash. Its tools must obey the same tenant rules, Row-Level Security and audit as the HTTP routes.

## Decision

- The loop is our own code, in the style of the ardanlabs ai-training examples (`cmd/examples/example09/step4`, `cmd/examples/example15/harness/agent.go`). There is no agent framework.
- `business/sdk/agent` holds the parts: the `Tool` interface, the `SUCCESS`/`FAILED` result envelope, `Caps`, one model call with compaction (`Ask`), and safe tool execution (`Execute`).
- The caps come from example15: maximum turns per run, maximum tool calls per turn, maximum output tokens, and a timeout per tool call.
- An unknown tool, arguments that are not a JSON object, a timeout and a panic all become a `FAILED` result. The model reads it on the next turn. The worker does not crash.
- `business/domain/agentbus` stores a run, every message and every approval in Postgres (`0004_agents.sql`, with RLS).
- Each turn is one job of kind `agent.turn` on the Postgres queue (ADR 0007). The model call runs outside a transaction. The answer, the tool results and the next turn job commit in one transaction.
- Each tool call runs in a savepoint. A failed tool undoes only its own writes.
- A tool with `RequiresApproval` does not run. The run waits in `waiting_approval` until a person approves or denies the call through `POST /api/v1/agent-runs/{id}/approvals`. A denial goes to the model as a `FAILED` result. Each decision writes an audit row.
- After a crash, the jobs reaper queues the turn again. The turn starts again from the stored messages.
- Compaction: when the estimated history is larger than `AGENT_CONTEXT_TOKENS`, the model gets a shorter copy. The first user message and the last `AGENT_KEEP_TURNS` turns stay. Old tool results are emptied first. Then the oldest turns are dropped whole. The stored history does not change. The run counts each compaction.
- Tools get the tenant, the user and the transaction from the run (`agentbus.Scope`). No tool takes a tenant id from the model.
- `foundation/llm` has two adapters on `net/http` and `encoding/json/v2`, with no SDK:
  - `openaicompat` for the Chat Completions API: OpenAI, OpenRouter, vLLM, Ollama and Kronk.
  - `anthropic` for the Messages API. It marks the system prompt and the last tool with `cache_control`.
- Kronk runs as a separate OpenAI-compatible or Anthropic-compatible server. The app does not link llama.cpp. Set `LLM_PROVIDER=openai` and `LLM_BASE_URL=http://<kronk-host>:11435/v1`.
- Each model call is a `gen_ai` client span with `gen_ai.operation.name`, `gen_ai.provider.name`, `gen_ai.request.model`, `gen_ai.response.model` and the `gen_ai.usage.*` token counts. Each tool call is an `execute_tool` span. No span or log holds prompt or completion text.
- The LLM client does not use the `safehttp` dialer. `LLM_BASE_URL` is operator config, and a local model server is on a private address on purpose. In production, `LLM_BASE_URL` must be `https`, or `http` to a private address or a Docker network name.
- `LLM_PROVIDER=none` is the default. Then `POST /api/v1/agent-runs` returns 503 with the detail "Agents are not configured.", and no turn handler runs.

## Consequences

- No new direct dependency. `deps.allow` does not change.
- A run survives a deploy, a crash and a model outage. A model error retries with the job backoff. On the last attempt the run fails.
- Each turn makes one model call. There is no streaming. The web screen polls every 2 s.
- A timed-out tool can leave its database connection broken. Then the turn fails and the job retries.
- A new agent is one package like `business/domain/agentbus/agents/projectsummarizer` and one line in the `agents` map in `api/services/app/main.go`.
- The OpenAI request uses `max_tokens`. OpenAI reasoning models want `max_completion_tokens`. Add it to the adapter when you use one of them.

## Alternatives

| Option | Version on 2026-12-20 | Why not in the backend |
|---|---|---|
| Eino (cloudwego/eino) | v0.9.24 stable, v0.10.0 in alpha | Before 1.0. Its pause and resume uses its own checkpoint store, a second state store next to the run tables and RLS. |
| ADK Go (google/adk-go) | v2.11.0 | Its own session model. The runs, RLS and audit would need an adapter to it. |
| Genkit Go (firebase/genkit) | go/v1.15.0 | Its flows and tracing overlap the job queue and the wide event. |
| Fantasy (charmbracelet/fantasy) | v0.48.6 | Before 1.0. A multi-provider client. Our two adapters cover the wire formats we use. |
| Pi (badlogic/pi-mono) | v1.10.0 | TypeScript. It is a good choice for a coding agent next to the app, not for a Go backend. |
| anthropic-sdk-go, openai-go | see ADR 0012 | Two large dependencies for one POST each. Kronk and vLLM need only the wire format. |

## Sources

- https://github.com/ardanlabs/ai-training (commit b28c8f2, 2026-11-01)
- https://github.com/ardanlabs/kronk (commit df32354, 2026-12-19)
- https://github.com/open-telemetry/semantic-conventions-genai (commit 2c35770, 2026-12-19): `docs/gen-ai/registry/spans/gen_ai.client.inference.md`, `gen_ai.execute_tool.md`
- https://docs.anthropic.com/en/docs/build-with-claude/prompt-caching
- https://platform.openai.com/docs/api-reference/chat/create
- https://github.com/cloudwego/eino
- https://github.com/google/adk-go
- https://github.com/firebase/genkit
- https://github.com/charmbracelet/fantasy
- https://github.com/badlogic/pi-mono
