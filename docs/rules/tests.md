# Test rules

What a test must find, what never gets deleted, and how tests are named.

## Tests

Keep a test only if it can find a real defect. Delete a test if one of these is true:

- It compares output with a stored snapshot.
- It only checks that a component renders.
- It checks display text or CSS class names.
- It only checks that a function was called.
- It replaces most of the code under test with mocks.
- It tests code that has no logic.
- It follows the same code path as a different test.

Do not rewrite a test to keep it. Do not add a test that matches one of the lines above.

Never delete a test of these kinds, even when it looks like a duplicate. Change one only when the behavior it guards changes on purpose, and say so in the change:

- Authorization: scopes, roles, run ownership, the approval gate, MCP hidden tools. For example `Test_AgentRunsBelongToTheirOwner` and `TestRiskDecidesWhoApproves`.
- Tenancy: one tenant can never read or change another tenant's rows. For example `Test_CrossTenantIsolation` and `Test_RowLevelSecurity`.
- Privacy: one person can never read another person's data, and secrets never reach logs, events or prompts. For example `Test_AgentMemoryIsPrivateAndCapped` and `TestRedactJSONHidesSecretsAtAnyDepth`.
- Migrations: `TestMigrationsAreExpandOnly`, `TestTenantColumnOnEveryTable` and the schema checks.
- Concurrency: crashes, retries, cancels and idempotency. For example `TestRunResumesAfterCrash`, `TestCancelDuringTurnStopsAtNextStep` and `Test_IdempotencyInProgress409`.

- Name each test for the behavior or the defect that it finds, for example `Test_CrossTenantIsolation` or `TestMigrationsAreExpandOnly`.
- Start the names of end-to-end tests in `api/services/app/tests` with `Test_`.
- Name subtests as `<action>-<status>`, for example `query-400`.
- Use a real Postgres from `dbtest.New(t)`. Do not mock a `Storer`.
- Use `testing` only. Do not add an assertion library.
- Use `testing/synctest` for time. Do not call `time.Sleep` in a test.

Enforcers: depguard bans testify and the mock and monkey-patch libraries. The keep list: review only. The antislop `monkeypatch` analyzer fails on a test that sets a package-level func or interface variable. forbidigo bans `time.Sleep` in tests. `dbtest.New` fails in CI when `TEST_DATABASE_URL` is not set. Test value: review only.

See docs/testing.md.
