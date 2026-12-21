# Data rules

Tables, tenancy columns, Row-Level Security and migrations.

## Data

- Give every table a `tenant_id` column with an index that starts with `tenant_id`. Start every other index on a tenant table with `tenant_id` too, except the primary key.
- If a table is global, add it to `globalTables` in `business/sdk/migrate/lint_test.go` with a reason. If an index must serve every tenant, add it to `indexExempt` there with a reason.
- Enable and force Row-Level Security on every table with `tenant_id`, with a `tenant_isolation` policy for every command. Any other policy opens rows to another scope: add it to `extraPolicies` in `api/services/app/tests/tenancy_test.go`. ADR 0019 has the scopes.
- Filter by `tenant_id` in every store query, also on tables with RLS.
- If a store query cannot filter by tenant, put `// tenant:exempt <reason>` on the line before it.
- Write migrations as new files `business/sdk/migrate/sql/NNNN_name.sql`. Do not edit an applied file.
- Write expand-only migrations. A `DROP`, `RENAME`, `TRUNCATE`, column type change, `SET NOT NULL`, `ALTER POLICY`, `DISABLE` or `NO FORCE ROW LEVEL SECURITY` needs a `-- contract: <release that stopped using it>` line in the comment right above that statement.
- Put `CREATE INDEX CONCURRENTLY` in its own file with a `-- migrate:no-transaction` line.
- Enqueue a job with `jobs.Enqueue` on the request transaction. Then the job commits or rolls back with the write.

Enforcers:
- `TestTenantColumnOnEveryTable` reads the migrated catalog. It fails on a table without a column named `tenant_id` that is not in `globalTables`, in any schema and however it was created.
- `TestTenantTableIndexesStartWithTenantID` fails on an index of a tenant table that does not start with `tenant_id` and is not in `indexExempt`.
- `TestMigrationsAreExpandOnly` fails on a destructive statement without its own `-- contract:` line.
- `migrate.Migrate` stores a checksum per file. A changed applied file stops the app at startup.
- `Test_RowLevelSecurity` reads the catalog. It fails when a table with `tenant_id` has RLS off or not forced, has no `tenant_isolation` policy, has a policy that is not in `extraPolicies`, or shows a row with no scope set. `rlsExempt` lists `sessions`. It also fails when the app role can bypass RLS.
- `Test_AppRoleCannotChangeSchema` fails when the runtime role owns a table or can alter one. Migrations run as the owner role through `MIGRATE_DATABASE_URL`: in production in the pre-deploy hook, before the new container starts. The production server never holds that URL. It checks the schema with `migrate.Check` and exits when a migration is missing.
- Job enqueue on the same transaction: review only.
