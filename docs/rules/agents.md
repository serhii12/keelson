# Agent rules

Coding agents as principals, and agents in the product.

## Agents as principals

An agent is a principal with fewer rights than the human owner. The limits below do not depend on the prompt.

| Rule | Enforcer |
|---|---|
| Do not approve a PR. | The agent posts a review only as a `COMMENT` event. A comment review cannot satisfy a required approval. The `main` ruleset requires one approval from a code owner, on the most recent push. The agent account is not a code owner. The repo setting "Allow GitHub Actions to create and approve pull requests" is off. |
| Do not deploy or touch production. | The agent identity has no production credential: no Tailscale, Infisical or SSH credential. Deploys run only from CI after a merge to `main`. The `main` ruleset requires an approving review, and only the owner is on its bypass list. |
| Do not apply or destroy infrastructure. | `.claude/settings.json` denies `tofu apply`, `tofu destroy`, `kamal deploy` and `kamal rollback`, and reads of `.env` files. These rules match the command as written only. The infra workflow applies only after a merge. This repo does not hold that workflow. |
| Do not read secrets. | Secret values live in Infisical only. The agent has no Infisical identity. The production deploy identity accepts only OIDC tokens from `refs/heads/main`. The dev box holds dev values only. The repo holds no real secret values, and `secret.String` prints `[redacted]`. |
| Do not change dashboards, alerts or telemetry. | The agent's Grafana token has the Viewer role. mcp-grafana runs with `--disable-write`. |
| Do not reach a production host. | The Tailscale ACL lets `tag:agent` reach only `tag:dev`. A policy test in the ACL file proves it. |
| Do not push to `main`. | The `main` ruleset blocks direct pushes, force pushes and deletion. |
| Do not merge when CI is red. | The `main` ruleset requires the `ci-ok` job. |
| Do not change repo settings or rulesets. | The agent token has no admin permission. |
| Stop and ask before a deploy, a rollback, a payment or a data delete. | Credential absence for deploy and rollback. Review only for the rest. |

## Agents in the product

- Put a new agent in `business/domain/agentbus/agents/<name>`. Add it to `All` in `business/domain/agentbus/agents/agents.go` and to the `agent` enum in `api/openapi.json`.
- List the agent's tools as registry action names. Give the agent `Scopes`. A tool runs only when the user and the agent both hold its scope.
- Set `Risk` on every action. An agent call waits for a person to approve it unless the action has low stakes and can be undone. MCP asks the user to confirm the same calls.
- Change a run's status only through `Run.MoveTo`. The transition table in `agentbus` refuses every other move.
- A run's screen `context` and the user's memory notes reach the model as JSON data in the system prompt. Never use them to grant a tool or a scope.
- Only a person decides an approval. An agent can never approve a call.
- Return `action.Fail` with a code, a message and a hint. Do not panic and do not return internal errors to the model.
- Do not add an agent framework or a provider SDK. See ADR 0013.
- When a person rates a run down with a correction, turn it into a case in `business/domain/agentbus/evals/cases` with `evals.FromRun`.

Enforcers: `TestApprovalGatesTool`, `TestRiskDecidesWhoApproves`, `TestRunRefusesIllegalMoves`, `TestCancelDuringTurnStopsAtNextStep`, `TestPromptCarriesOnlyTheUsersNotesAsData`, `TestToolNeedsUserAndAgentScope`, `TestBudgetStopsRun`, `TestBadToolCallsFailAndRunContinues`, `TestToolPanicDoesNotStopWorker`, `TestRunStopsAtTurnCap`, `TestRunResumesAfterCrash`, `Test_AgentRunsAreTenantScoped`, `Test_AgentRunsBelongToTheirOwner`, `TestRunStopsWhenUserLosesAccess`, `Test_AgentCannotApproveToolCalls`, `Test_AgentToolWritesAreAudited`, `Test_Evals` and `Test_FeedbackBecomesRegressionCase`. RLS on the agent tables.
