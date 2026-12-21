# Keelson

Keelson builds it. Slipway ships it.

[![ci](https://github.com/<owner>/keelson/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/<owner>/keelson/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/<owner>/keelson/badge)](https://scorecard.dev/viewer/?uri=github.com/<owner>/keelson)

This repo is the starting point for a multi-tenant web app. It has a Go API with Postgres, an MCP server for agents, and an optional React app in the same binary. Kamal deploys it with Slipway to one server, where it shares that server's Postgres with other apps.

Every new Go service starts from this repo.

## Quick start

You need Go 1.21 or later, and Docker or a running Postgres 16 or later. `make setup` prints a fix line for anything that is missing.

<!-- web:start -->
Full stack (you also need pnpm):

1. `make setup`
2. `make fakeidp &`
3. `make run`, then open http://localhost:3000 and sign in as `alice`.

Backend only: run `scripts/strip-frontend.sh` first. It deletes the web app and leaves a backend that passes `make check`. Add `--dry-run` to see the plan. Then:

<!-- web:end -->
1. `make setup`
2. `make run`, then `curl localhost:3000/llms.txt`.

A first action call from the shell, with `make fakeidp` and `make run` up:

```sh
export APP_TOKEN="$(bin/app token)"   # dev only: alice signs in at the fake IdP
bin/app call list_projects --json '{"limit":5}'
```

To start your own service from this template, run `scripts/init.sh <owner>/<name>` in place of `make setup`. It rewrites the module path, the image names and the Kamal service, then runs `make setup` and `make check`. Add `--dry-run` to see the changes first.

The defaults in `api/services/app/config.go` work on a laptop. Copy `.env.example` to `.env` only to change one. make, `scripts/setup.sh` and `bin/app` all read `.env`. To use another Postgres, database name or port, set `DATABASE_URL` and `MIGRATE_DATABASE_URL` there: `make setup` creates that database and its roles on the server that the URLs name. To move the app off port 3000, set `PORT`. Sign-in, the fake IdP and the MCP resource follow it. Run `make check` to run every CI step that needs no browser, Docker or Kamal. docs/rules/workflow.md lists the CI jobs it leaves out.

## Stack

| Layer | Choice | Version |
|---|---|---|
| Language | Go | 1.27.5 |
| HTTP | `net/http` ServeMux, own `foundation/web` | stdlib |
| Database | PostgreSQL, pgx | 18.7, pgx 5.13.0 |
| Tenancy | Shared schema, Row-Level Security | |
| Jobs | Postgres `jobs` table, `SKIP LOCKED` | |
| Auth | OIDC BFF sign-in with go-oidc and x/oauth2, RFC 9068 bearer tokens | go-oidc 3.22.0, oauth2 0.38.0 |
| Agents | Action registry, MCP server (2026-07-28), own agent runner | |
| Rate limits | x/time/rate | 0.16.0 |
| Telemetry | OpenTelemetry, one wide event per request | 1.48.0 |
| API contract | OpenAPI 3.1, oasdiff | 1.46.0 |
| CLI | the service binary, `flag.FlagSet` per subcommand | stdlib |
| Frontend | React with React Compiler, TanStack Router and Query, StyleX | 19.3.1, 1.0.0, 1.171.0, 5.108.9, 0.19.2 | <!-- web -->
| Build and lint (web) | Node, pnpm, Vite+, oxlint with anti-slop rules, TypeScript, React Doctor | 26.15.1, 12.30.1, 1.11.1, 1.98.0, 7.1.2, 0.9.23 | <!-- web -->
| Typed client | openapi-typescript, openapi-fetch | 7.13.0, 0.17.0 | <!-- web -->
| Browser tests | Playwright | 1.66.1 | <!-- web -->
| Lint (Go) | golangci-lint, govulncheck, antislop analyzers (`tools/antislop`) | 2.16.0, 1.11.0 |
| Secret scan | `scripts/secret-scan.sh`, gitleaks | 8.30.1 |
| Deploy | Kamal, kamal-proxy, Hetzner, Cloudflare, Tailscale, Infisical | 2.13.0, 0.10.5 |

docs/adr/README.md has the reason for each choice.

## Layout

| Path | Holds |
|---|---|
| `api/services/app` | `main`, config, wiring and the CLI |
| `api/frontends/web` | The React app. Go embeds its `dist/` into the binary. | <!-- web -->
| `api/tooling/fakeidp` | The development identity provider |
| `api/openapi.json` | The API contract. The binary embeds it. |
| `app/` | The HTTP layer, the MCP server and `/llms.txt` |
| `business/` | Domain logic, the action registry and the Postgres adapters |
| `foundation/` | Packages with no business meaning |
| `tools/antislop` | The Go anti-slop analyzers. A separate Go module, so `golang.org/x/tools` versions stay out of the app build. |
| `zarf/` | The compose file for local Postgres and the alert rules. Production Postgres and the collector are the server's shared `platform-db` and `platform-otel`. |
| `Dockerfile`, `config/deploy.yml`, `.kamal/` | The image and the Kamal deploy, with the pre-deploy migration hook. They stay at the root because Slipway builds the repo root and Kamal reads `config/` there. |
| `.github/workflows/` | `ci`, plus `deploy`, `rollback` and `restore-drill`, which call Slipway pinned by SHA |

## First deploy

Do these steps by hand, in this order. Each one names the place where you do it. docs/deploy.md explains the parts. Slipway README.md has the general form of the same steps.

Slipway is the deploy kit at https://github.com/serhii12/slipway. You can use it as is, or a fork of it.

`<owner>` is a placeholder. In a keelson reference, it is your GitHub user or organization, and `scripts/init.sh` fills it in. In a Slipway reference (`<owner>/slipway`, `ghcr.io/<owner>/slipway-backup`), it is the owner of the Slipway repo you use, and `scripts/pin-slipway.sh --repo` fills it in.

Before you start

1. GitHub: pick the Slipway repo, `serhii12/slipway` or your fork. For a fork, run its `backup-image` workflow on `main`, and in the package settings of `slipway-backup`, set the visibility to Public.
2. Do Slipway README.md, "Set up the platform once", if you have not done it. It creates the Cloudflare accounts, the Hetzner project, the private infra repo with its OpenTofu state, the server `prod-1` (a cpx22 in hel1 by default) with its shared Postgres `platform-db` and collector `platform-otel`, and the infra identities in Infisical and Tailscale.

Pin and push this repo

3. Your machine: from this repo, run `scripts/pin-slipway.sh --repo <owner>/slipway <Slipway tag or SHA>` and read the diff. Then run it again with `--write`. It pins the three workflows and the backup image by SHA and digest, and checks the image provenance when `gh` is signed in. CI fails until this is done.
4. Your machine: replace each `<...>` value and each `example.com` name. `make deploy-check` checks the result.

   | Value | File | Where it comes from |
   |---|---|---|
   | `app.example.com` | `config/deploy.yml` (`proxy.host`, `PUBLIC_ORIGIN`), `.github/workflows/deploy.yml` and `rollback.yml` (`app_url`) | Your app host name in the Cloudflare zone |
   | `https://idp.example.com` | `config/deploy.yml` (`OIDC_ISSUER`) | Your identity provider |
   | `<bucket-prefix>` | `config/deploy.yml` (`R2_BUCKET`) | The bucket prefix in `terraform.tfvars` of the infra repo |
   | `<backup-account-id>` | `config/deploy.yml` (`RCLONE_CONFIG_R2_ENDPOINT`) | The account ID of the Cloudflare backup account |
   | `<age-public-key>` | `config/deploy.yml` (`AGE_RECIPIENT`) | Step 8 |

5. GitHub: create the public repo `<owner>/keelson` and push. Then read its IDs:

   ```sh
   gh api repos/<owner>/keelson --jq '"\(.owner.login)@\(.owner.id)/\(.name)@\(.id)"'
   gh api repos/<owner>/keelson/actions/oidc/customization/sub
   ```

   The first command prints `<owner>@<owner id>/keelson@<repo id>`. The OIDC subject of this repo on `main` is `repo:<owner>@<owner id>/keelson@<repo id>:ref:refs/heads/main`. The field `sub_claim_prefix` of the second command must hold the same IDs. If it does not, opt in to the immutable subject, as Slipway README.md, "Find the OIDC subject of a repo", says.

Hetzner, Cloudflare and Tailscale, through the infra repo

6. Infra repo: add the app to `apps.auto.tfvars.json` with `"name": "keelson"`, `"hostname": "<app host>"`, `"server": "prod-1"` and `"repo": "<owner>@<owner id>/keelson@<repo id>"`. Merge. The infra workflow creates the DNS record in Cloudflare, the R2 bucket `<prefix>-keelson` with its lock, the Tailscale tag `tag:ci-keelson` and the app's Tailscale identity. Copy the outputs `ts_client_ids` and `ts_audiences` for keelson from the apply log.
7. Cloudflare, backup account: create an R2 API token with Object Read & Write on the bucket `<prefix>-keelson` only. If the zone has no Origin CA certificate yet, create one for the app host in the traffic account.

Keys and secrets

8. Your machine: run `age-keygen -o keelson-backup.txt`. Put the public key that it prints into `AGE_RECIPIENT` in `config/deploy.yml`.
9. Healthchecks.io: create two checks, a daily backup check and a monthly drill check. Copy their ping URLs.
10. Identity provider: create the client `keelson` with the redirect URL `https://<app host>/auth/callback`. Set the access token lifetime to 15 minutes or less.
11. Infisical: create the project `keelson` with the environment `prod`. At `/`, add these secrets. Make each database password with `openssl rand -hex 32`, a different one for each role. `keelson` is the app name with dashes changed to underscores.

    | Secret | Value |
    |---|---|
    | `DATABASE_URL` | `postgres://keelson_app:<password>@platform-db:5432/keelson?sslmode=require` |
    | `MIGRATE_DATABASE_URL` | `postgres://keelson_owner:<password>@platform-db:5432/keelson?sslmode=require` |
    | `BACKUP_DATABASE_URL` | `postgres://keelson_backup:<password>@platform-db:5432/keelson?sslmode=require` |
    | `APP_KEY` | `openssl rand -hex 32` |
    | `OIDC_CLIENT_SECRET` | From step 10 |
    | `CLOUDFLARE_ORIGIN_CERT`, `CLOUDFLARE_ORIGIN_KEY` | The Origin CA certificate and key, PEM |
    | `RCLONE_CONFIG_R2_ACCESS_KEY_ID`, `RCLONE_CONFIG_R2_SECRET_ACCESS_KEY` | The R2 token of step 7 |
    | `HC_PING_URL`, `HC_DRILL_URL` | The ping URLs of step 9 |

    Leave `WEBHOOK_SECRET` and `LLM_API_KEY` out until you turn those features on. Write a rotate-by date in the comment of each secret. docs/deploy.md, "Secrets", lists them.
12. Infisical: create the project `keelson-drill` with the environment `prod`. At `/`, add `AGE_IDENTITY`: the `AGE-SECRET-KEY-...` line of `keelson-backup.txt`. Then delete `keelson-backup.txt`.
13. Infisical: create the machine identity `keelson-deploy` with OIDC auth. Set the discovery URL and the issuer to `https://token.actions.githubusercontent.com`, the subject to `repo:<owner>@<owner id>/keelson@<repo id>:ref:refs/heads/main` and the audience to `https://github.com/<owner>`. Add the claim `job_workflow_ref` with the value `<owner>/slipway/.github/workflows/*@*`. Give it the role Viewer on the project `keelson`, and on no other project.
14. Infisical: create the identity `keelson-drill` in the same way, with the claim `job_workflow_ref` set to `<owner>/slipway/.github/workflows/restore-drill.yml@*`. Give it the role Viewer on the project `keelson-drill` only.

    Infisical Free allows 5 machine identities. The platform uses 2 and each app 2.

GitHub settings

15. GitHub, repo settings, Variables: set `TS_CLIENT_ID` and `TS_AUDIENCE` (step 6), `INFISICAL_IDENTITY_ID` and `INFISICAL_PROJECT` (step 13 and the project slug of `keelson`), `INFISICAL_DRILL_IDENTITY_ID` and `INFISICAL_DRILL_PROJECT` (step 14 and the project slug of `keelson-drill`). Add no Actions secrets.
16. GitHub, repo settings, Rules: add a ruleset on `main` that requires a pull request with one approval from a code owner and the status check `ci-ok`. Put only yourself on the bypass list.

First boot and first deploy

17. Your machine, from a Slipway checkout, on the tailnet as an admin: make the database `keelson` and its three roles on the server's shared Postgres. The script reads the three URLs of step 11 and sends the SQL on stdin. A second run changes only the passwords.

    ```sh
    DOCKER_HOST=ssh://deploy@prod-1 infisical run --env=prod --projectId=<id of project keelson> -- scripts/app-database.sh keelson
    ```

    Then, from this repo, boot the backup accessory once. Kamal logs in to GHCR on the server first, so give it a token with `read:packages`, and log out after.

    ```sh
    gh auth refresh -s read:packages
    export KAMAL_REGISTRY_PASSWORD="$(gh auth token)"
    infisical run --env=prod --projectId=<id of project keelson> -- kamal accessory boot backup
    kamal registry logout
    ```
18. Your machine: in `.github/workflows/deploy.yml`, set `first_deploy: true`. Merge it to `main`. `ci` runs, then `deploy`. The pre-deploy hook runs the first migration.
19. Your machine: in the next pull request, set `first_deploy: false` again.
20. Run `/release-check`. The release counts only when `/version.json` shows the SHA and `/up` returns 200.
21. GitHub, Actions: after the first nightly backup at 03:00 UTC, run the `restore-drill` workflow by hand.
22. UptimeRobot: add an HTTP check of `https://<app host>/up` every 5 minutes.
23. Telemetry backend: add the rules of `zarf/otel/alerts.md`, filtered by `service.name = keelson`.

## Read next

- llms.txt: the index for coding agents.
- AGENTS.md: rules for coding agents, and what enforces each rule.
- docs/cli.md: the CLI, its exit codes and the doctor checks.
- docs/architecture.md: a request step by step, layers, tenancy, ports.
- docs/security.md: the threat model.
- docs/testing.md: test policy and how to run tests.
- docs/deploy.md: deploy, rollback, backups and the account checklist.
- docs/adr/README.md: one record per stack decision.
- `make map`: every exported interface, with its doc sentence.
