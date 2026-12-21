# AGENTS.md

These are the rules for coding agents in this repo. This file is the map. The full text of each rule is in the linked file under `docs/`. Each rule names its enforcer. The enforcer stops the change when an agent ignores the prompt. A rule that has no enforcer says "review only".

Read docs/architecture.md before you change a request path. Read docs/adr/README.md before you change the stack. Read docs/security.md before you change auth, tenancy, secrets or agent tools.

## Start

| Command | What it does |
|---|---|
| `make setup` | Prepares a clean clone and ends with `bin/app doctor --json`. A second run changes nothing. |
| `make check` | Runs every CI step that needs no browser, Docker or Kamal. docs/rules/workflow.md lists both sets. |
| `go test ./<package>/...` | Runs the tests of one package. |
| `make map` | Prints every exported interface with its doc sentence. |
| `bin/app help --json` | Lists the CLI commands, flags, settings and exit codes. See docs/cli.md. |

- After each change, run the tests of the package that you changed.
- Run `make check` once before you report that a task is done.
- If `make check` fails, report the failure. Do not report success.
- Run `make map` first when you need to find where a behavior lives.

## Where the rules are

| Area | File |
|---|---|
| Commands, CI, stack changes | docs/rules/workflow.md |
| Layers, platform first, dependencies | docs/rules/layers.md |
| Actions, requests, errors | docs/rules/api.md |
| Tables, tenancy, migrations | docs/rules/data.md |
| Comments, Go anti-slop | docs/rules/style.md |
| Tests | docs/rules/tests.md and docs/testing.md |
| Frontend | docs/rules/frontend.md | <!-- web -->
| Agents as principals, agents in the product | docs/rules/agents.md |
| Telemetry | docs/rules/telemetry.md |
| Threat model | docs/security.md |
| CLI | docs/cli.md |

## Rules and enforcers

| Rule | Enforcer |
|---|---|
| CI runs every step of `make check`, plus e2e, the image and the clean-clone jobs. Merge only with `ci-ok` green. | The `main` ruleset requires the `ci-ok` job, which needs every other CI job. |
| Do not pass a failing check with a retry, a skip or a longer timeout. | forbidigo bans `t.Skip`. CI settings: review only. |
| Imports go app -> business -> foundation. No SQL in the app layer. | depguard and forbidigo in `.golangci.yml`. The app to api direction: review only. |
| Use the platform feature before a library. | depguard bans the libraries in the table in docs/rules/layers.md. The other rows: review only. |
| Every direct dependency has a line in `deps.allow` and an ADR. | `scripts/deps-check.sh`. ADR presence: review only. |
| A new capability starts as a registry action that every door reads. | `action.NewRegistry` at startup, `Test_MCPGates`, `Test_MCPContract`, `Test_ActionParity`, `Test_UnknownArgumentsFailBeforeBackend`. |
| Every route has an access label. The tenant comes from the principal only. | `Test_RoutesRequireCredentials`, `Test_UnknownPaths`, `Test_CrossTenantIsolation`, Row-Level Security. |
| Every problem has a stable `code` and a `hint`. A 5xx shows no detail. | `Test_ServerErrorsAreGeneric`, `Test_BearerTokenVerification`, `Test_OpenAPI`. |
| Every table has `tenant_id` and RLS. Migrations are expand-only. | `TestTenantColumnOnEveryTable`, `TestMigrationsAreExpandOnly`, migration checksums, `Test_RowLevelSecurity`, `Test_AppRoleCannotChangeSchema`. |
| Comments say why. Exported names have one doc sentence. | revive `exported`. The rest: review only. |
| No `any` to avoid a type decision. | `bin/antislop` in `make lint` and CI. |
| A test stays only if it finds a real defect. Never delete the keep list. | depguard bans testify and mock libraries. antislop `monkeypatch`. The keep list: review only. |
| The web app calls the API only through the generated client. | oxlint config, `Test_OpenAPI`, the CI `openapi` job, `oasdiff breaking` on pull requests. | <!-- web -->
| An agent never approves a PR, deploys, reads secrets or pushes to `main`. | The `main` ruleset, CODEOWNERS, credential absence, `.claude/settings.json`. See docs/rules/agents.md. |
| A product agent call waits for a person unless low stakes and reversible. | `TestApprovalGatesTool`, `TestRiskDecidesWhoApproves`, `Test_AgentCannotApproveToolCalls` and the list in docs/rules/agents.md. |
| Requests and jobs report on the wide event. Logs hold no secrets. | `Test_RootSpanCarriesTenant`, `Test_EveryRequestIsObserved`, `Test_LogsHoldNoSecrets`. |
| No real key in the tree. | `make secrets` in `make check`, gitleaks in CI. |
| The CLI never prompts, takes tokens from the environment only, and exits 0, 1, 2 or 3. | `TestOnlyServeStartsTheServer`, `TestDoctorFailsNotReadyAndPrintsNamesNeverValues`, `Test_CLICallConfirmsOnlyWithYes`. |
| `make setup` works on a clean clone. | The CI `first-try` job. |
| The backend-only strip still passes `make check`. | The CI `backend-only` job. | <!-- web -->
| Change the stack only with a new ADR. | Review only. `scripts/deps-check.sh` catches a new dependency. |

<!-- web:start -->
## Backend only

`scripts/strip-frontend.sh` removes the web app and leaves a backend that passes `make check`. Run it with `--dry-run` first. Without the web app, every unknown path gets the 404 problem.
<!-- web:end -->
