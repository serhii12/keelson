# Deploy

This app deploys with Slipway: Kamal 2.13.0 on one Hetzner server behind Cloudflare. ADR 0009 has the reasons. Slipway owns the deploy, rollback and drill workflows, the backup image and the OpenTofu modules. This file covers what is special to this app and links the Slipway docs for the rest.

- Slipway: https://github.com/serhii12/slipway. The link works after the owner pushes Slipway.
- The first deploy, step by step: README.md, "First deploy".

Items marked "unverified" have not run on a real server yet.

## Release flow

A merge to `main` starts the `ci` workflow. When `ci` passes on that push, the `deploy` workflow starts. It calls the Slipway deploy workflow, pinned by full commit SHA. Each step must pass before the next one starts.

1. A human approves and merges the pull request. The `main` ruleset requires the `ci-ok` job.
2. `ci` passes on the merge commit. `deploy` starts on the `workflow_run` event.
3. Slipway checks that the commit is in the history of `main`. It reads the live SHA from `https://<app host>/version.json`. It skips the deploy when production already runs a newer commit.
4. Slipway builds the image once, tagged `ghcr.io/serhii12/keelson:<full sha>`.
5. Slipway runs that image against an empty Postgres 18.7 with `DATABASE_URL` and `PORT` only. The app migrates, `/up` must return 200, and `/version.json` must show the SHA. The `image` job in `ci` runs the same check before the merge.
6. Slipway pushes the image, writes an SBOM of its digest and signs build provenance and the SBOM as GitHub artifact attestations. Then it verifies the provenance of that digest. A failed check stops the deploy.
7. Slipway joins the tailnet as `tag:ci-keelson` and reads the secrets of the Infisical project `keelson`. Both use GitHub OIDC. GitHub holds no secret.
8. Slipway runs `kamal deploy --skip-push --version=<sha>`. Kamal pulls the image on the server.
9. Kamal runs `.kamal/hooks/pre-deploy`. The hook runs `app migrate` from the new image, in a container of its own, as the `keelson_owner` role. See "Migrations".
10. kamal-proxy starts the new container and calls `GET /up` every 1 s. Traffic moves only after a 200. The old container drains.
11. Slipway removes the secrets from the job. It polls the public `/version.json` until it shows the SHA and `/up` returns 200.

The deploy is done only after step 11. Run `/release-check` to confirm.

## Migrations

Migrations run before the new container starts. The serving container never holds the owner role.

- `.kamal/hooks/pre-deploy` is Slipway's template with `migrate_command="migrate"`. It runs on the deploy machine and starts `docker run --rm --network kamal <image>:<sha> migrate` over Tailscale SSH on the server of the backup accessory, which is the server that runs `platform-db`.
- The hook hands the job's `MIGRATE_DATABASE_URL` to that container as `DATABASE_URL`, with `-e DATABASE_URL` and no value. Docker copies the value from the hook's env. The URL is in no command line and in no log. `.kamal/secrets` does not list `MIGRATE_DATABASE_URL`, so no Kamal container gets it.
- `app migrate` takes `pg_advisory_lock(727001)`, so two migrations cannot race.
- With `APP_ENV=production`, `app migrate` uses `MIGRATE_DATABASE_URL`, or `DATABASE_URL` when that is empty, and refuses a URL without `sslmode=require` or `verify-full`, or with a well-known password. The hook sets no `APP_ENV`. Slipway's `app-database.sh` refuses the same weak URLs before the roles exist.
- On `kamal rollback`, the hook does nothing. A rollback restores code only.
- In production, the server does not migrate. At start it checks that the database has every migration that the binary embeds. It exits when one is missing. `/up` returns 503 `migrating` until that check passes. The server refuses to start when `MIGRATE_DATABASE_URL` is set.
- Outside production, the server migrates at start. It uses `MIGRATE_DATABASE_URL`. If that is empty, it uses the dev owner URL when `DATABASE_URL` is the dev default, and `DATABASE_URL` in all other cases. The deploy smoke test sets `DATABASE_URL` only, so this is how its empty database gets migrated.

Unverified: the hook over Tailscale SSH with `DOCKER_HOST=ssh://deploy@prod-1`. The Slipway drill uses the same method.

## What the app does during a deploy

- `/up` returns 200 `ok` only when the database answers a ping within 2 s. kamal-proxy waits 5 s for `/up`.
- `/up` does not depend on the identity provider. The app starts when the issuer is down. Sign-in answers 503 and bearer tokens get 401 until OIDC discovery succeeds. The app retries discovery at most once every 5 s.
- On SIGTERM, `/up` returns 503 `draining`. The app waits 3 s, then shuts down the HTTP server within 20 s, then stops the job workers.

## Required Kamal settings

Keep these in `config/deploy.yml`.

```yaml
proxy:
  app_port: 3000
  forward_headers: true
  healthcheck:
    path: /up
    interval: 1
    timeout: 5
deploy_timeout: 120
drain_timeout: 30
servers:
  web:
    hosts:
      - prod-1
    stop_timeout: 30
```

CAUTION: Keep `stop_timeout: 30` on the web role. Kamal stops a proxied role after 10 s by default. That kills the app during its drain, and requests in flight fail.

The app refuses to start when `SHUTDOWN_DRAIN_DELAY` plus `SHUTDOWN_TIMEOUT` is 30 s or more.

### App container limits

The web role runs with these Docker options:

| Option | Why |
|---|---|
| `memory: 512m`, `cpus: 1` | Other apps share the server. `GOMEMLIMIT` is 90% of the memory limit. |
| `read-only: true` | The binary writes nothing but `/tmp`. Code that gets in cannot change the image. |
| `tmpfs: /tmp:rw,noexec,nosuid,size=64m` | The only writable path. Nothing in it can run. |
| `cap-drop: ALL` | Port 3000 needs no capability. |
| `security-opt: no-new-privileges:true` | No process can gain privileges through setuid. |

The migrate container of the pre-deploy hook runs with the same last three options.

## Database

The database is on the server's shared Postgres, `platform-db` on the `kamal` network. The Slipway platform runs it, with the collector `platform-otel`. Slipway docs/design.md, "One Postgres per server", has the reasons. This repo boots neither: `config/deploy.yml` has only the `backup` accessory.

- Slipway's `scripts/app-database.sh keelson` makes the database `keelson` and its three roles from the three URLs in the Infisical project `keelson`. A second run changes only the passwords. README.md "First deploy" runs it.
- `platform-db` serves TLS 1.3 and refuses a connection without it. Every URL uses `sslmode=require`. The app refuses any weaker `sslmode` in production.
- Each role reaches only its own database. One app cannot use every connection of the server: the database has a connection limit.

### Roles

None is a superuser. Local development, `make setup` and the tests use the same names and attributes. `scripts/pg-init-app-role.sh` makes them on a laptop or in CI.

| Role | Rights | Used by |
|---|---|---|
| `keelson_owner` | Owns the database and every table | `app migrate` in the pre-deploy hook only |
| `keelson_app` | `SELECT`, `INSERT`, `UPDATE`, `DELETE`. Owns nothing, `NOBYPASSRLS`, `NOINHERIT`. | The app |
| `keelson_backup` | `SELECT` only, read-only transactions, `BYPASSRLS` | The backup accessory. `pg_dump` refuses tables with `FORCE ROW LEVEL SECURITY` for any other non-superuser role. |

### Logs

`platform-db` logs each statement that runs longer than 250 ms and each lock wait longer than 1 s. Bind values stay out of the log, because they can hold user data. `platform-otel` ships the container logs to the telemetry backend, tagged by container.

## Environment variables

| Name | Default | Production value |
|---|---|---|
| `APP_ENV` | `dev` | `production`. Turns on the checks below. |
| `GIT_SHA` | `dev` | The full commit SHA. Set by the image build. Must not be `dev`. |
| `HTTP_HOST` | `0.0.0.0` | Keep the default. |
| `PORT` | `3000` | Keep the default. |
| `DEBUG_ADDR` | `127.0.0.1:6060` | Loopback or a private address. pprof and expvar listen here. |
| `PUBLIC_ORIGIN` | `http://localhost:$PORT` | `https://<app host>`. Must be https. Production has no default. |
| `CORS_ORIGINS` | empty | Empty for a same-origin app. Exact origins only. Never `*`. |
| `CLIENT_IP_HEADER` | empty | `CF-Connecting-IP`. Required, or every client shares one rate limit. |
| `TRUSTED_PROXIES` | `cloudflare` | Keep the default. The app reads `CLIENT_IP_HEADER` only when the hop before kamal-proxy is in Cloudflare's ranges. kamal-proxy appends that hop to `X-Forwarded-For`. A client that reaches the origin directly is limited by its own address. Update the ranges in `mid.CloudflareRanges` when Cloudflare changes https://www.cloudflare.com/ips. |
| `MAX_BODY_BYTES` | `1048576` | Keep the default unless a route needs more. |
| `READ_HEADER_TIMEOUT` | `5s` | Keep the default. |
| `READ_TIMEOUT` | `15s` | Keep the default. |
| `WRITE_TIMEOUT` | `30s` | Keep the default. |
| `IDLE_TIMEOUT` | `120s` | Keep the default. |
| `REQUEST_TIMEOUT` | `30s` | Keep the default. The deadline of one handler. It must be at most `WRITE_TIMEOUT`. An event stream is written after the handler returns and ends on its own 5 minute limit. |
| `DATABASE_URL` | `keelson_app` on `127.0.0.1:5432/keelson` | Secret. `postgres://keelson_app:<password>@platform-db:5432/keelson?sslmode=require`. Production has no default. |
| `MIGRATE_DATABASE_URL` | empty | Secret, for the pre-deploy hook only. `postgres://keelson_owner:<password>@platform-db:5432/keelson?sslmode=require`. The server refuses to start in production when it is set. |
| `DB_MAX_CONNS` | `10` | Size for the server. |
| `OIDC_ISSUER` | `http://127.0.0.1:9999` | The identity provider URL. Must be https. |
| `OIDC_CLIENT_ID` | `keelson` | The client id of the BFF. |
| `OIDC_CLIENT_SECRET` | `dev-secret` | Secret. Must not be the default. |
| `OIDC_API_AUDIENCE` | `keelson-api` | The `aud` of access tokens for API clients. |
| `OIDC_MAX_TOKEN_LIFETIME` | `15m` | The app refuses a bearer token with `exp - iat` above it, or with no `iat`. Set the access token lifetime in the identity provider to this value or less. |
| `SESSION_IDLE` | `8h` | Keep the default. |
| `SESSION_ABSOLUTE` | `168h` | Keep the default. |
| `OTEL_SERVICE_NAME` | `keelson` | `keelson`. The shared collector keeps each app apart by this name. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | empty | `http://platform-otel:4318`, the server's shared collector. Empty writes one `canonical-log-line` JSON line per request and per job. A URL with no path gets `/v1/traces`. |
| `OTEL_SAMPLE_RATIO` | `1` | Keep `1`. The collector samples whole traces. |
| `WEBHOOK_SECRET` | empty | Secret. Set it to turn on `POST /hooks/demo`. |
| `APP_KEY` | dev key | Secret. 64 hex characters (`openssl rand -hex 32`). Seals webhook subscription secrets and signs MCP confirmations. Must not be the default. |
| `LLM_PROVIDER` | `none` | `openai` (any OpenAI-compatible server, Kronk included) or `anthropic`. `none` turns agent runs off. |
| `LLM_BASE_URL` | empty | Empty uses the public API of the provider. `http` only to a private address or a Docker network name. |
| `LLM_API_KEY` | empty | Secret. |
| `LLM_MODEL` | empty | Required when `LLM_PROVIDER` is not `none`. |
| `LLM_TIMEOUT` | `120s` | One model call. |
| `AGENT_MAX_TURNS`, `AGENT_MAX_TOOL_CALLS`, `AGENT_MAX_OUTPUT_TOKENS` | `8`, `8`, `2048` | Caps per run, per turn and per model call. |
| `AGENT_TOOL_TIMEOUT` | `10s` | One tool call. |
| `AGENT_CONTEXT_TOKENS`, `AGENT_KEEP_TURNS` | `24000`, `4` | Compaction starts above the estimate and keeps the last turns. |
| `SHUTDOWN_DRAIN_DELAY` | `3s` | Keep the default. |
| `SHUTDOWN_TIMEOUT` | `20s` | Keep the default. The sum with the drain delay must stay under 30 s. |

Run the binary with `--help` to see the same list. The `deploy-config` job in CI fails when `config/deploy.yml` sets a name that the app does not read, or when its production env fails the app's own validation. Run it locally with `make deploy-check`.

With `APP_ENV=production`, the app refuses to start when a dev default is still set. It checks `PUBLIC_ORIGIN`, `OIDC_ISSUER`, `OIDC_CLIENT_SECRET`, `DATABASE_URL`, `APP_KEY`, `GIT_SHA`, `CLIENT_IP_HEADER`, `DEBUG_ADDR` and `LLM_BASE_URL`. It also refuses a set `MIGRATE_DATABASE_URL`.

In production, a database URL must be a `postgres://` URL with these properties:

- The password is not empty, not the user name, and not a well-known password such as `postgres`, `password` or a dev password.
- `sslmode` is `verify-full`. `require` is allowed only without `sslrootcert`, because `require` encrypts but accepts any certificate. Use `require` only on the private Docker network of one host.

## Secrets

Every secret value lives in Infisical. GitHub holds only identifiers. Write the rotate-by date in the Infisical comment of each secret when you create or rotate it. The platform owner and the app owner are both you in a one-person shop.

### Infisical project `keelson`, environment `prod`

Only the identity `keelson-deploy` can read this project.

| Secret | Owner | Scope | Rotate by |
|---|---|---|---|
| `DATABASE_URL` | app owner | `keelson_app` on `platform-db`. DML only. | 180 days after creation |
| `MIGRATE_DATABASE_URL` | app owner | `keelson_owner` on `platform-db`. Owns the schema. The pre-deploy hook only. | 180 days after creation |
| `BACKUP_DATABASE_URL` | app owner | `keelson_backup` on `platform-db`. Read-only. | 180 days after creation |
| `OIDC_CLIENT_SECRET` | app owner | The BFF client at the identity provider | 365 days after creation |
| `APP_KEY` | app owner | Seals webhook secrets, signs MCP confirmations | Only after a leak. See "Rotate a secret". |
| `WEBHOOK_SECRET` | app owner | `POST /hooks/demo` | 365 days after creation |
| `LLM_API_KEY` | app owner | The model provider account | 90 days after creation |
| `CLOUDFLARE_ORIGIN_CERT`, `CLOUDFLARE_ORIGIN_KEY` | platform owner | TLS between Cloudflare and kamal-proxy for the zone | 30 days before the certificate expires |
| `RCLONE_CONFIG_R2_ACCESS_KEY_ID`, `RCLONE_CONFIG_R2_SECRET_ACCESS_KEY` | platform owner | Object read and write on the bucket `<prefix>-keelson` only | 90 days after creation |
| `HC_PING_URL`, `HC_DRILL_URL` | app owner | One Healthchecks.io check each | Only after a leak |

### Infisical project `keelson-drill`, environment `prod`

Only the identity `keelson-drill` can read this project.

| Secret | Owner | Scope | Rotate by |
|---|---|---|---|
| `AGE_IDENTITY` | platform owner | Decrypts every dump of this app, and of no other app | 365 days after creation |

These values need no rotation: `KAMAL_REGISTRY_PASSWORD` is the job's `GITHUB_TOKEN`. CI logs in to the server with Tailscale SSH and has no SSH key. The GitHub variables are identifiers.

The platform secrets of the infra repo are in Slipway [docs/secret-rotation.md](https://github.com/serhii12/slipway/blob/main/docs/secret-rotation.md).

### Infrastructure and runtime

OpenTofu in the private infra repo creates the containers for secrets: the tailnet tag and identity of the app, its R2 bucket and lock, and the DNS record. It never creates, reads or stores a secret value. People put the values in Infisical. The deploy job reads them at run time.

## Rotate a secret

Rotating an app secret is one Infisical edit and one redeploy. It needs no infrastructure apply. Slipway [docs/secret-rotation.md](https://github.com/serhii12/slipway/blob/main/docs/secret-rotation.md) has the procedures for the R2 token, the age identity and the platform tokens. The procedures below are special to this app.

### A database role password

Follow Slipway [docs/secret-rotation.md](https://github.com/serhii12/slipway/blob/main/docs/secret-rotation.md), "A database password", with `<app>` = `keelson`. It updates the URL in Infisical, runs `scripts/app-database.sh keelson`, re-runs the deploy and reboots the backup accessory. Then run `/release-check`.

### APP_KEY

A new key makes the stored webhook secrets unreadable. Their deliveries fail until each subscription is created again. Rotate only after a leak.

1. Make a new key: `openssl rand -hex 32`.
2. Update `APP_KEY` in Infisical. Re-run the last successful `deploy` workflow.
3. Create each webhook subscription again.

### OIDC_CLIENT_SECRET, WEBHOOK_SECRET, LLM_API_KEY

1. Make the new value at the provider. Keep the old one active.
2. Update it in Infisical. Re-run the last successful `deploy` workflow.
3. Run `/release-check`. Then revoke the old value at the provider.

## Rollback

Run the `rollback` workflow from the Actions tab on `main`. Give the last good SHA and type `keelson` to confirm. Find the last good SHA in the deploy history.

- The workflow reads the live schema version through `keelson-backup`. It refuses to cross a migration that can break the old code: `DROP`, `RENAME`, `TRUNCATE` or a type change. Slipway `scripts/rollback-guard.sh` does the check.
- `kamal rollback` starts the old image that is already on the server. Kamal keeps 5 old containers.
- The pre-deploy hook does not migrate on a rollback.
- The old binary checks only the migrations that it embeds. Newer expand-only migrations do not stop it.
- At the end, the workflow polls the public `/version.json` for the SHA.

WARNING: Do not roll back across a contract migration. The old code reads a column or table that no longer exists. Fix forward with a new commit.

A rollback restores code only. The schema stays as it is.

## Backups

The `backup` accessory is the Slipway backup image, pinned by SHA and digest. Slipway [docs/design.md](https://github.com/serhii12/slipway/blob/main/docs/design.md), "A backup counts only after a restore", has the details.

- Every night at 03:00 UTC it runs `pg_dump -Fc` as `keelson_backup` with `BACKUP_DATABASE_URL`.
- It encrypts the dump with `age` to the public key in `AGE_RECIPIENT`. The private key is in the Infisical project `keelson-drill` only. It is never on the server.
- It uploads the dump and a receipt to the R2 bucket `<prefix>-keelson`. The receipt holds the newest row of `schema_migrations` (column `id`) and an exact row count per table, from the same snapshot as the dump.
- The bucket lock keeps each dump for at least 35 days. The lifecycle rule removes it after 42 days.
- Each run pings Healthchecks.io at start and at success.
- The backup image uses the same Postgres major as the database.
- Hetzner whole-disk backups are the second layer.

## Monthly restore drill

The `restore-drill` workflow in this repo runs on the first day of each month. Run it by hand after the first nightly backup too. It calls the Slipway drill.

1. It restores the newest dump into a throwaway Postgres on `prod-1`, on an internal Docker network.
2. It fails on any difference from the receipt, row counts too, and on a dump older than 26 hours.
3. It pings the Healthchecks.io drill check.

Run `/restore-drill` to read the evidence. A backup counts only after a drill restores it.

## Restore production from a dump

Follow Slipway [docs/restore.md](https://github.com/serhii12/slipway/blob/main/docs/restore.md). Use these values:

| Name | Value |
|---|---|
| `APP` | `keelson` |
| `HOST` | `prod-1` |
| `DB` | `keelson` |
| `OWNER` | `keelson_owner`, which owns every table |

The procedure runs `scripts/app-database.sh keelson` again, which applies the grants.

## Replace the host

A broken server is replaced, never repaired. Follow Slipway [docs/host-replacement.md](https://github.com/serhii12/slipway/blob/main/docs/host-replacement.md). It runs `tofu apply -replace` on the tailnet key and the server together. For this app:

- The platform steps boot `platform-db` and `platform-otel`, and run `scripts/app-database.sh keelson`.
- At step 8, boot the proxy and the `backup` accessory of this app.
- Restore the dump as in "Restore production from a dump", then re-run the last successful `deploy` workflow. The pre-deploy hook finds no pending migration.

## Alerts and uptime

`zarf/otel/alerts.md` has the alert rules of this app and the first steps for each one. Put the rules in the alerting tool of the telemetry backend. Filter each one by `service.name = keelson`, because the collector is shared.

The outside uptime check is UptimeRobot. It checks `https://<app host>/up` every 5 minutes, from outside the server and outside the collector. It still fires when the whole server is down, when every other rule is silent.

## Edge and origin

The Slipway `cloudflare-dns` module sets the zone. Slipway [docs/design.md](https://github.com/serhii12/slipway/blob/main/docs/design.md), "The edge filters requests before the origin", has the details.

- Full (strict) TLS with the Cloudflare Origin CA certificate in kamal-proxy.
- The Cloudflare Free Managed Ruleset, or the Cloudflare Managed Ruleset on Pro.
- One rate-limit rule per visitor IP. Set its threshold above the per-IP limit of the app (20 requests per second, burst 60), so the app answers first with 429.
- The origin lock is the Hetzner firewall. It opens ports 80 and 443 to the Cloudflare IP ranges only.
- Authenticated Origin Pulls are off. kamal-proxy cannot request or check a client certificate, so a pull certificate alone protects nothing. Other Cloudflare customers share the Cloudflare IP ranges. This is an open gap. Cloudflare Tunnel or a TLS proxy that checks client certificates would close it.

## Infrastructure

The server, firewall, tailnet policy, DNS and the R2 bucket live in your private infra repo. It uses the Slipway OpenTofu modules and the Slipway `infra.yml` workflow. Set it up once with Slipway README.md, "Set up the platform once". This repo holds no OpenTofu code.

## Account and platform checklist

Check each item before the first real user. Check it again every quarter.

Root and break-glass access
- [ ] The root or owner login of each provider (Hetzner, Cloudflare, GitHub, Infisical, Tailscale) has a hardware key.
- [ ] Root credentials are used only for break-glass. Daily work uses a separate account.
- [ ] The break-glass steps are written down offline.

Account layout
- [ ] Production has its own Hetzner project.
- [ ] Cloudflare has two accounts: one serves traffic, one holds backups and OpenTofu state.
- [ ] The app has its own Infisical projects `keelson` and `keelson-drill`.
- [ ] The R2 bucket `<prefix>-keelson` has its own token, scoped to that bucket only.

No long-lived keys
- [ ] GitHub holds no secret. It holds only the variables `TS_CLIENT_ID`, `TS_AUDIENCE`, `INFISICAL_IDENTITY_ID`, `INFISICAL_PROJECT`, `INFISICAL_DRILL_IDENTITY_ID` and `INFISICAL_DRILL_PROJECT`.
- [ ] Tailscale and Infisical trust only the subject `repo:serhii12@<owner id>/keelson@<repo id>:ref:refs/heads/main`, and only from a Slipway workflow (`job_workflow_ref`).
- [ ] The tailnet key for a new server is single-use and expires in 1 h.

Network shape
- [ ] The Hetzner firewall allows TCP 80 and 443 from Cloudflare IP ranges only.
- [ ] Port 22 is open only on the tailnet. `tag:ci-keelson` may log in as `deploy` on `prod-1` only.
- [ ] No database port is published. The database refuses connections without TLS.
- [ ] `DEBUG_ADDR` is loopback or private.
- [ ] Open gap: no Authenticated Origin Pulls and no Cloudflare Tunnel. See "Edge and origin".

Data, keys and backups
- [ ] Nightly backups are encrypted with age. The private key is not on the server.
- [ ] The backup job connects as `keelson_backup`. It does not use the superuser URL.
- [ ] The R2 bucket lock is on.
- [ ] The last restore drill passed less than 35 days ago.
- [ ] The app role is non-superuser and `NOBYPASSRLS`. Run `kamal app exec --reuse "/app doctor"` and read the `db-role` check.

Detection
- [ ] Healthchecks.io alerts on a missed backup or drill.
- [ ] UptimeRobot checks `/up` through Cloudflare every 5 minutes.
- [ ] The rules of `zarf/otel/alerts.md` are in the telemetry backend.
- [ ] The deploy job fails when the public URL does not serve the new SHA.
- [ ] Each provider sends login and token-creation alerts to the owner. Unverified: not set up yet.

## Not yet verified on a live server

- The pre-deploy hook: Docker over Tailscale SSH from the CI runner, and the migrate container on the `kamal` network.
- `scripts/app-database.sh` from Slipway against `platform-db`. `scripts/pg-init-app-role.sh` runs the same role and grant SQL on a local Postgres 16, and the tests run on those roles.
- The app container with `read-only`, `cap-drop: ALL` and `no-new-privileges`.
- `stop_timeout: 30` on the web role holds the app through a full drain.
- Memory per app on a CX33 with three real apps.
- The items in Slipway README.md, "What is not verified yet".
