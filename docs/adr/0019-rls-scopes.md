# 0019. Row-Level Security on every tenant table, with three scopes

Status: Accepted
Date: 2026-12-21

## Context

ADR 0006 put Row-Level Security on the tenant tables that requests touch. Three tables with `tenant_id` had no policy: `memberships`, `audit_events` and `jobs`. A red team showed that the runtime role, with no tenant set, could read every tenant's audit events and update any membership. Every store query filtered by tenant, so this was a missing second lock, not a live leak.

Three kinds of code must read rows of more than one tenant:

- Sign-in and bearer auth list one person's memberships before a tenant is known.
- The job worker claims, finishes and requeues the jobs of every tenant.
- The expiry sweeps delete old idempotency keys and used nonces of every tenant.

## Decision

Every table with a `tenant_id` column has RLS enabled and forced, and a `tenant_isolation` policy for every command that compares `tenant_id` with `app.tenant_id`. A transaction sets one of three scopes with `set_config(..., true)`, so the scope ends with the transaction:

| Scope | Set by | Opens |
|---|---|---|
| `app.tenant_id` | `sqldb.InTenantTx`, `sqldb.SetTenant` | Every row of one tenant. A transaction serves one tenant: setting a second one fails with `ErrOtherTenant`. |
| `app.user_id` | `sqldb.SetUser`, in `userdb` | Read only: the `memberships` rows of that one person, in every tenant. |
| `app.platform = 'on'` | `sqldb.InPlatformTx` | `jobs` of every tenant. Read and delete only: `idempotency_keys` and `used_nonces`. Never audit events or memberships. |

- forbidigo allows `sqldb.InPlatformTx` only in `business/sdk/jobs`, `business/sdk/idem` and `business/sdk/nonce`, and in tests.
- A refused sign-in has no tenant. The `tenantless_insert` policy lets any scope write an audit event with a NULL `tenant_id`. No app scope reads those rows. An operator reads them with the backup role.
- An audit store opened on the pool writes each event in its own tenant transaction.
- `sessions` keeps no RLS. Its `tenant_id` is the session's active tenant, not an owner. The token hash is the credential. Every query is keyed by the token hash or the session id, before any tenant is known, and no query lists sessions.

`Test_RowLevelSecurity` reads the catalog. It fails when a table with `tenant_id` lacks RLS or FORCE, lacks `tenant_isolation`, has a policy that is not in its `extraPolicies` list, or shows a row to a transaction with no scope. `rlsExempt` lists `sessions` with the reason. `TestScopesShowOnlyTheirRows` proves what each scope opens.

## Consequences

- A forgotten tenant filter on any tenant table returns no rows of another tenant.
- Tests that inspect rows across tenants use `dbtest.Database.Admin`, a superuser pool.
- A data migration that reads tenant rows sees none, because the owner role is subject to FORCE. It must set a scope.
- The scopes are settings that the runtime role can set. RLS here catches a forgotten filter. It does not stop SQL injection, which can set any scope. Hand-written, parameterized SQL is the defense against that (ADR 0017).

## Alternatives

- A separate worker role with BYPASSRLS. Rejected: a third database URL and role in every environment, and the worker would see every table, not only jobs.
- SECURITY DEFINER functions owned by the schema owner, with policies that trust `current_user <> session_user`. Stronger against SQL injection. Rejected for now: the job queue and the sweeps would move into SQL functions, and each change would need a migration.
- Leave the three tables without RLS and document it. Rejected: the docs promised RLS on every tenant table, and the red team showed the gap.

## Sources

- https://www.postgresql.org/docs/current/ddl-rowsecurity.html (FORCE, permissive policies combine with OR, DELETE reads through SELECT policies)
- https://www.postgresql.org/docs/current/functions-admin.html (set_config with is_local)
