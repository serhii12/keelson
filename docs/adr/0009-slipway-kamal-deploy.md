# 0009. Deploy with Slipway: Kamal on one Hetzner server

Status: Accepted
Date: 2026-12-20

## Context

The owner ships a new small app often and works alone. The deploy must need no panel, no Kubernetes and no long-lived secret in CI.

## Decision

The app deploys with Slipway, pinned by full commit SHA. docs/deploy.md has the steps, and README.md "First deploy" the setup.

- Kamal 2.13.0 and kamal-proxy 0.10.5 on a Hetzner CX33, or a CPX22 while CX is out of stock. Kamal comes from the Slipway lockfile with checksums.
- Cloudflare in Full (strict) mode, with a Cloudflare Origin CA certificate in kamal-proxy. The zone runs a managed WAF ruleset and one rate-limit rule.
- The Hetzner firewall opens 80 and 443 to Cloudflare IP ranges only.
- SSH only over Tailscale SSH, with no SSH key. CI joins as `tag:ci-keelson`, which may log in as `deploy` on its own server only.
- CI reads the secrets of the Infisical projects `keelson` and `keelson-drill` with GitHub OIDC. Each project has its own identity. Every trust rule uses the immutable subject `repo:<owner>@<owner-id>/<repo>@<repo-id>:ref:refs/heads/main` and pins `job_workflow_ref` to a Slipway workflow.
- The deploy starts only after the `ci` workflow passes on the push to `main`.
- The image is built once, tagged with the full commit SHA, and smoke-tested on an empty Postgres 18.7 with `DATABASE_URL` alone. Then it is pushed, its provenance and SBOM are attested, the provenance is verified, and `kamal deploy --skip-push --version=<sha>` runs.
- Migrations run in a Kamal pre-deploy hook, as the schema owner, in a container of their own. The serving container holds only the runtime role. In production it checks the schema and never migrates.
- A deploy is done when the public `/version.json` shows the SHA and `/up` returns 200.
- Actions are pinned by full SHA. Dependabot moves the pins after a 7-day cooldown.
- `deploy_timeout: 120`, `drain_timeout: 30`.
- The web role sets `stop_timeout: 30`. Kamal stops proxied roles after 10 s by default, which kills the app during its 3 s drain delay plus 20 s shutdown. The app refuses a drain delay plus shutdown timeout of 30 s or more.
- Nightly `pg_dump -Fc | age | rclone` to the app's own R2 bucket, with a bucket lock of at least 35 days and a 42-day lifecycle. A monthly restore drill proves the backup.

## Consequences

- The deploy config is in git and reviewable.
- One server is one failure domain. Hetzner whole-disk backups and R2 dumps cover data, not uptime.
- The firewall allowlist is the only origin protection. Cloudflare rates an IP allowlist "moderately secure", because other Cloudflare customers share the same IP ranges. Authenticated Origin Pulls are off: kamal-proxy cannot check a client certificate, so the setting would protect nothing. This is an open gap.
- The deploy job runs in no GitHub environment. GitHub does not allow `environment` on a job that calls a reusable workflow, and the Slipway trust rules use the branch subject. The `main` ruleset and the `job_workflow_ref` claim limit who can deploy.
- Before Slipway is pinned, CI fails in the `deploy-config` job and nothing deploys.

## Alternatives

- Dokploy panel. Rejected: panel state is outside git.
- Cloudflare Tunnel. Not chosen: it adds a second agent on the server, and the firewall allowlist needs none. Reconsider it to close the origin gap.
- Kubernetes. Rejected: too much to run for one person.

## Sources

- Slipway: https://github.com/serhii12/slipway. The link works after the owner pushes Slipway.
- https://kamal-deploy.org/docs/configuration/overview/ (stop_timeout: "10s (Docker default) for proxied roles")
- https://kamal-deploy.org/docs/configuration/proxy/
- https://github.com/basecamp/kamal/releases/tag/v2.13.0
- https://developers.cloudflare.com/fundamentals/security/protect-your-origin-server/
- https://developers.cloudflare.com/ssl/origin-configuration/ssl-modes/full-strict/
- https://docs.github.com/en/actions/reference/workflows-and-actions/reusing-workflow-configurations (keywords allowed on a job that calls a reusable workflow)
