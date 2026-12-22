# Workflow rules

Commands, CI and stack changes. AGENTS.md links here.

## Commands

| Command | What it does |
|---|---|
| `make setup` | Prepares a clean clone: pinned tools, Postgres, roles, migrations, seed data and the web app. It ends with `bin/app doctor --json`. A second run changes nothing. |
| `make test` | Runs every Go test with `-race`. Unchanged packages come from the Go test cache. Database tests use `TEST_DATABASE_URL`, which the Makefile sets for `make dev-db`. |
| `make evals` | Replays the agent eval set and turns rated runs into regression cases. `make test` runs the same tests. |
| `make lint` | Runs golangci-lint, the antislop analyzers and `go tool govulncheck`. |
| `make secrets` | Greps the tree for known secret key prefixes. gitleaks in CI is the deep scan. |
| `make lint-plugin` | Builds golangci-lint with the antislop module plugin from `.custom-gcl.yml` and runs it with `.golangci.antislop.yml`. CI does not use it. |
| `make deps` | Compares `deps.allow` with `go.mod` and, when the web app exists, its `package.json`. |
| `make check` | Runs the CI steps that need no extra service: `make deps`, `make secrets`, `go mod verify` and `go mod tidy -diff`, then at the same time (`scripts/parallel.sh`): `go vet`, golangci-lint, the antislop tests and analyzers, govulncheck, and the Go tests as CI runs them (`-race -shuffle=on -count=1`). When the web app exists, it then runs `make web-check` on its own, because the web build empties the `dist` folder that the Go packages embed: oxlint, format, `tsc`, unit tests, React Doctor, the build, the size budget and the generated client check. Then `scripts/ci-local.sh` runs `oasdiff breaking` against `main` and, when gitleaks is installed, gitleaks on the history and the tree. |
| `make map` | Prints every exported interface with its doc sentence. |
| `make web` | Builds the React app into `api/frontends/web/dist`. | <!-- web -->
| `make dev-db` | Starts a local Postgres in Docker from `zarf/compose/compose.yaml`. |
| `make fakeidp` | Starts the fake OIDC provider for local sign-in. |
| `make run` | Runs the app on http://localhost:3000. |
| `bin/app help` | Lists the CLI commands. `bin/app doctor` checks the machine. See docs/cli.md. |

- After each change, run the tests of the package that you changed, for example `go test ./business/domain/agentbus/...`.
- Run `make check` once before you report that a task is done.
- `make setup` turns on `.githooks/pre-push`, which runs `make check` before each push. It leaves a `core.hooksPath` that you set yourself.
- If `make check` fails, report the failure. Do not report success.
- Run `make map` first when you need to find where a behavior lives.

Enforcer: CI runs every step of `make check`. CI also runs the steps that need a browser, Docker, Kamal or a clean runner: Playwright e2e, the image smoke test, `make setup` on a clean clone, the backend-only strip, the deploy config check and the collector check. The branch ruleset on `main` requires the `ci-ok` job, which needs every other CI job. The per-package test step: review only.

### CI stays strict

- Do not make a failing check pass with a retry, a skip or a longer timeout.
- Do not add `t.Skip`, a retry loop in a test, `continue-on-error`, or a larger `timeout-minutes` to `.github/workflows/ci.yml`.
- When a test is slow or flaky, find the cause and fix it. Report it if you cannot fix it.
- Each stage of each CI job has a time limit in `.github/ci-stage-limits.json`: queue, setup, lint, typecheck, build, tests and `make check`. `ci-ok` prints the times and a warning when a job goes over. It does not fail, because runner speed and queue time change with GitHub's load. Set the limits from 20 or more real runs before they block a merge.
- On a pull request, `go-test` runs only the packages that `scripts/affected-go-packages.sh` selects, when the repo variable `CI_SELECT_TESTS` is `true`. The selector fails closed: a file outside every Go package runs the whole suite. Set the variable only with a merge queue on `main`, because the queue (`merge_group`) and every push to `main` run the whole suite.

Enforcer: forbidigo in `.golangci.yml` bans `t.Skip`, `t.Skipf` and `t.SkipNow`. The one exception is `dbtest.New` on a machine without `TEST_DATABASE_URL`; in CI it fails instead. CI settings: review only.

## Stack changes

- Change a framework, database, router, client library, bundler or host only with a new ADR in `docs/adr/`.
- Run `/stack-check` once on each new model release.
- Run `/retro` every two weeks.
- Run `/release-check` after a deploy. Run `/restore-drill` once a month.
- Each CI run uploads a `metrics` artifact with one line from `scripts/metrics.sh`. GitHub keeps it for 90 days. `/retro` downloads the artifacts of the runs on `main`. CI has no write access to the repo, so it commits no history file.
- `/retro` writes each lesson back to this file or to a file in `docs/`.

Enforcer: review only. `scripts/deps-check.sh` catches a new dependency without a line in `deps.allow`.
