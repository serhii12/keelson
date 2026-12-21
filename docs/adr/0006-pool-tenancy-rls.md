# 0006. Pool model tenancy with Row-Level Security

Status: Accepted. ADR 0019 extends RLS to every table with `tenant_id`.
Date: 2026-12-20

## Context

The app is multi-tenant. A tenant is a team, a company or, in a marketplace, a vendor. A missing tenant filter is the most common API flaw (OWASP API1:2023, Broken Object Level Authorization).

## Decision

- All tenants share one database and one schema (the pool model).
- Users are global, keyed by issuer and subject. `memberships` joins users to tenants with a role: owner, admin or member.
- The session holds the active tenant. `PUT /api/v1/me/tenant` switches it after a membership check.
- A bearer token can name a tenant with the `org_id` claim. The membership table must agree.
- Every tenant table has `tenant_id` and an index that starts with it.
- Tenant tables that requests touch have RLS enabled and forced, with a policy on `NULLIF(current_setting('app.tenant_id', true), '')::uuid`.
- The app database role is not a superuser and has `NOBYPASSRLS`.
- Store queries also filter by `tenant_id`. RLS is the second lock.
- A tenant-to-database routing table is the escape hatch. It can move one very large tenant to its own database later.

## Consequences

- One migration run serves all tenants.
- A noisy tenant can slow others. Per-tenant rate limits reduce this.
- Policies must stay simple. Joins in a policy caused sequential scans at Svix, so we denormalize `tenant_id` into each table.

## Alternatives

- Schema per tenant. Rejected: migrations run once per tenant.
- Database per tenant (silo). Rejected as the default. Kept for one large tenant through the routing table.
- Shard by tenant from day one. Rejected: Slack moved off workspace sharding because huge tenants made hot shards.

## Sources

- AWS Prescriptive Guidance, SaaS multi-tenant managed PostgreSQL: "RLS is required to prevent cross-tenant access" in the pool model
- https://www.notion.com/blog/sharding-postgres-at-notion (480 logical shards on 32 databases)
- https://slack.engineering/scaling-datastores-at-slack-with-vitess/
- https://www.svix.com/blog/row-level-security-defense-in-depth/
- https://owasp.org/API-Security/editions/2023/en/0xa1-broken-object-level-authorization/
- Citus docs, tenant isolation
