# Testing

## Policy

A test stays only if it can find a real defect.

Delete a test if one of these is true:

- It compares output with a stored snapshot.
- It only checks that a component renders.
- It checks display text or CSS class names.
- It only checks that a function was called.
- It replaces most of the code under test with mocks.
- It tests code that has no logic.
- It follows the same code path as a different test.

Do not rewrite a test to keep it. Do not add a test that matches one of the lines above.

For each test that stays, you must be able to name the defect that it finds in one line. If you cannot name a defect, delete the test.

## Names

- Name the test for the defect or the behavior, for example `Test_CrossTenantIsolation` or `TestMigrationsAreExpandOnly`.
- Start the names of end-to-end tests in `api/services/app/tests` with `Test_`.
- Name subtests as `<action>-<status>` or `<action>-<status>-<case>`, for example `query-400`.
- Do not put rule numbers, ticket ids or document names in a test name.
- Put the reason for a non-obvious check in the failure message. Do not write a comment that repeats the check.

## Where tests go

| What | Where | Database |
|---|---|---|
| HTTP behavior end to end | `api/services/app/tests/` | yes, through `apitest.New(t)` |
| Migration rules | `business/sdk/migrate/` | the lint tests need none |
| Pure functions with logic | next to the code, `<name>_test.go` | no |

`api/services/app/tests/` runs the real handler from `mux.WebAPI` with a fake OIDC provider. It is the main test suite. Most defects that matter (tenant leaks, auth bypass, error leaks, lost writes) show only there.

## Real Postgres

- Every database test calls `dbtest.New(t)`. It creates a new database, runs all migrations and drops the database at the end.
- The test connects as a role that is `NOSUPERUSER NOBYPASSRLS`, so RLS applies as in production.
- Do not mock a `Storer`. Do not add a mock generator.
- Tests run in parallel. Each test has its own database, so tests do not share rows.

## Run the tests

1. Start Postgres and create the roles: `make setup`, or `make dev-db` for Postgres only.
2. Run `make test`. It runs `go test -race ./...`. Go reuses a cached result for a package whose code, files and environment did not change.

CI runs `go test -race -shuffle=on -count=1 ./...`. The database tests depend on Postgres, which the test cache cannot see, so CI never reuses a cached result. Locally, add `-count=1` to run a cached package again.

The Makefile sets `TEST_DATABASE_URL` to the local Postgres from `make dev-db`. To use another server, export it first:

```sh
export TEST_DATABASE_URL='postgres://postgres:postgres@127.0.0.1:5432/postgres?sslmode=disable'
```

To run one test:

```sh
go test ./api/services/app/tests -run 'Test_Projects$' -count=1
```

`TEST_DATABASE_URL` must be a superuser URL. The test helper uses it to create the roles and the test databases. The roles are the ones that the server gives the app: `keelson_owner` owns each test database and runs the migrations, tests connect as `keelson_app`, which has DML rights only, and `Database.ReadOnly` logs in as `keelson_backup`. They have the server's attributes and grants, and the dev password, which is the role name. A test that must break the schema on purpose uses `Database.Owner`.

When `TEST_DATABASE_URL` is not set:

- On a laptop, database tests skip.
- In CI (`CI=true`), database tests fail. A green CI run always includes the database tests.

## Time and concurrency

- Use `testing/synctest` for code that waits. Do not call `time.Sleep` in a test.
- `make test` runs with `-race`.
- Use `t.Parallel()` in every test that can run in parallel. paralleltest reports the ones that do not.
