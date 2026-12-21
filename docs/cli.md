# CLI

The service binary is also the operator CLI. `make setup` builds it as `bin/app`. In the image it is `/app`. Outside production it reads `.env` from the working directory, as make does. A variable set in the environment wins over the file.

`bin/app help --json` prints the full catalog: every command, its flags, every setting and the exit codes. The table in `api/services/app/cli.go` generates it, so it cannot drift from the code.

## Commands

| Command | What it does |
|---|---|
| `app` or `app serve` | Runs the API, sign-in, jobs and the web app. |
| `app migrate [--dry-run]` | Applies pending migrations as the `MIGRATE_DATABASE_URL` owner role. An empty `MIGRATE_DATABASE_URL` uses the dev owner URL with the dev `DATABASE_URL`, else `DATABASE_URL`. With `APP_ENV=production` it refuses a URL without TLS. The deploy's pre-deploy hook runs it with the owner URL in `DATABASE_URL`. `--dry-run` lists them and applies none. |
| `app seed [--dry-run]` | Adds the fakeidp user `alice`, her tenant and three sample projects. Refused when `APP_ENV` is `production`. A second run adds nothing. |
| `app doctor` | Checks the Go toolchain, the config, Postgres, the runtime role, migrations, the identity provider, the model, the web app and the ports. |
| `app routes` | Lists every HTTP route with its access label, scope and action. |
| `app actions [--remote]` | Lists the registry actions. `--remote` lists the tools that `APP_TOKEN` can call on a running app. |
| `app token [--user alice] [--scope ...]` | Development only. Signs in at the fake IdP (`make fakeidp`) as a seeded user and prints an access token whose audience is `PUBLIC_ORIGIN/mcp`. `export APP_TOKEN=$(bin/app token)`. Refused unless `APP_ENV` is `dev` and `OIDC_ISSUER` is the fake IdP. The token lasts 10 minutes. |
| `app call <action> --json '{...}' [--yes] [--dry-run]` | Runs one action on a running app through `POST /mcp`. |
| `app openapi` | Prints the OpenAPI contract. |
| `app version` | Prints the commit SHA and the Go version. |
| `app help [command]` | Prints the catalog, or one command with its flags and settings. |

## Rules

- Every command takes `--json` and prints one stable JSON document. Without it, the output is text for people.
- `call` takes its arguments in `--json` and always prints JSON.
- Nothing prompts. A call that needs confirmation fails with `confirmation_required` unless you add `--yes`.
- `call` and `actions --remote` read the bearer token from `APP_TOKEN` only. There is no token flag, and the CLI never prints the token. The token must name `<APP_URL>/mcp` as its audience.
- `APP_URL` is the base URL of the running app. `--url` overrides it. The default is `PUBLIC_ORIGIN`.
- `--dry-run` on `call` makes the server check the arguments, the scope, the role and the feature flag, and run nothing.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | OK |
| 1 | The command failed. stderr has the code, the message and the hint. |
| 2 | Usage error, for example an unknown command or flag. |
| 3 | Not ready: at least one `doctor` check failed. |

An error on stderr has the same `code` and `hint` as the HTTP problem body for the same failure. With `--json`, stderr holds one JSON object:

```json
{"code":"confirmation_required","message":"Delete a project. Confirm delete_project {\"id\":\"...\"}?","hint":"Run the same command again with --yes to confirm."}
```

## Doctor checks

Each check has a status (`ok`, `warn`, `fail` or `skip`), a message and a fix line. Only `fail` makes doctor exit 3.

| Check | Fails when | Warns when |
|---|---|---|
| `go` | `go` is older than the `toolchain` line of `go.mod` | |
| `config` | a setting is invalid, or production lacks a required setting | |
| `database` | Postgres at `DATABASE_URL` does not answer. The message names its `host:port/db` and role, never the password. | |
| `db-role` | the runtime role is a superuser or has `BYPASSRLS` | |
| `migrations` | a migration is pending or changed | |
| `oidc` | | the issuer discovery does not answer |
| `llm` | | `LLM_PROVIDER` is `none` |
| `web` | the web app is not built into the binary | |
| `ports` | | `PORT` or `DEBUG_ADDR` is in use |

The `go` check skips outside a source checkout. The `web` check skips in a backend-only service. Doctor prints the names of settings, never their values.
