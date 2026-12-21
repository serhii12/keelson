# Action, request and error rules

How a capability becomes an action, a route and an error.

## Actions

A new capability starts as an action in the registry.

- Define the action once with `action.Action[In, Out]` from `business/sdk/action`. Put the definitions in `app/domain/<name>app/actions.go`.
- Add the actions to `Registry` in `app/sdk/mux/mux.go`. HTTP routes, agent tools, MCP at `POST /mcp` and later the CLI read that registry.
- Give each action a `verb_noun` name, a title, a description of 250 characters or less, a scope, a `Class` and a `Risk`.
- An action serves every door (HTTP, agent and MCP) by default. To leave a door out, set `Doors` and give the reason in `DoorsWhy`.
- Give a `Toolset` other than core to an action that most MCP callers do not need. Set `Admin` for tenant-admin actions and `Feature` for actions that a flag turns on. Every door enforces both.
- Set `Next` and `Pattern`, so MCP results and server instructions name the next step.
- See docs/adr/0015-mcp-server.md for the MCP rules.
- Serve each HTTP route of an action with `actionhttp.Handler` and `actionhttp.Route`.
- See docs/adr/0014-action-registry.md.

Enforcers: `action.NewRegistry` stops the app at startup on a bad name, a long description, a verb that does not match the class, a string argument without `maxLength`, an array without `maxItems`, a `Next` action that does not exist, or a secret-like argument. `Test_MCPGates` and `Test_MCPContract` fail when a new action breaks a gate or has no fixture. `Test_ActionParity` fails when a write route has no action, an action that serves HTTP has no route, or an agent tool is not an action. `NewRegistry` stops the app when an action leaves a door out without `DoorsWhy`. `Test_UnknownArgumentsFailBeforeBackend` fails when an action reads the database before it rejects an unknown argument.

## Requests

- Register every route in the `Routes` function of its `app/domain/*app` package.
- Give every route a `web.Route` with an `Access` label: `public`, `session`, `bearer` or `session|bearer`.
- Wire new domains only in `app/sdk/mux/mux.go`.
- Return a `web.Encoder` from each handler. Do not write to the `http.ResponseWriter`.
- Take the tenant from `auth.Principal` only. Do not read a tenant id from the path, query, body or a header.
- On a tenant route, put `mid.Transaction` in the route chain after `mid.Authenticate`.
- Get the database handle with `mid.GetTx`. Do not pass the pool to handler or business code.
- Enqueue jobs and write audit rows on that same transaction.
- Map public sort names to business fields with `order.Parse`. Map business fields to columns only in the store.

Enforcers:
- `Test_RoutesRequireCredentials` walks `App.Routes()`. It fails on a route with no `Access` label. `Test_UnknownPaths` fails when an unknown `/api/` path returns HTML.
- `Test_CrossTenantIsolation` signs in as two tenants. It fails when tenant B can read, change, delete or list tenant A's rows.
- Postgres Row-Level Security is the second lock. A query outside `mid.Transaction` has no `app.tenant_id`, so it sees zero rows. The test database role is `NOSUPERUSER NOBYPASSRLS`, as in production.

## Errors

- Convert decode and validation errors with `errs.From(err)`.
- Wrap unknown errors with `errs.Wrap(errs.Internal, err, "")`.
- Write the 4xx `Message` for the client. Do not put input values, SQL text or internal names in it.
- Do not put detail in a 5xx. The error middleware sends one generic problem body with the `trace_id` for every 5xx.
- Return the same 401 body for every authentication failure. Log the real reason at debug level.
- Every problem body has a stable `code` and a `hint`. The hint names the next step. List each code in the `Problem` schema in `api/openapi.json`.

Enforcer: `Test_ServerErrorsAreGeneric` forces a 5xx and fails when the body holds more than the generic problem. `Test_BearerTokenVerification` fails when two 401 bodies differ. `Test_OpenAPI` fails when a code is not in the `Problem` schema.
