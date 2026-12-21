---
name: stack-check
description: Re-asks the stack question on a new model. Scaffolds the same app from scratch without reading this repo's code, then compares the picks with docs/adr and reports differences with sources. Use when asked for /stack-check, or once on each new model release.
---

# Stack check

The aim is a second opinion from the new model. Do not let this repo steer the answer before step 3.

## Steps

1. Do not read the code, AGENTS.md or `docs/adr/` yet.
2. Write down a scaffold plan for this brief, from scratch:
   - A multi-tenant SaaS web app with a Go backend, Postgres, a React frontend behind a login, OIDC sign-in, background jobs and one small server.
   - For each layer, pick one tool and give its version.
   - The layers are: HTTP router, database driver, migrations, job queue, auth, API contract and client types, telemetry.
   - Also: frontend framework, frontend router, data fetching, styles, build tool, test tools, lint, deploy, secrets, backups.
   - Give one reason for each pick.
3. Now read `docs/adr/` and `deps.allow`.
4. Compare your plan with the ADRs, layer by layer.
5. For each difference, check the current facts against live sources: release pages, official docs, changelogs. Note the date you checked.

## Report

Write one table:

| Layer | ADR pick | New-model pick | Same or different | Evidence for each side, with links and dates |

Then list the differences that the evidence supports, most important first. For each one, say which ADR it would change.

## Rules

- Do not edit an ADR, `deps.allow`, `go.mod` or `api/frontends/web/package.json`.
- Ask the owner before any ADR change. A change needs a new ADR, not an edit of an old one.
- Do not invent versions or sources. If you cannot confirm a fact, mark it as unknown.
