# Frontend rules

The React app and its typed API client.

## Frontend

- Use the React Compiler. Do not add `useMemo`, `useCallback` or `React.memo` for speed.
- Keep `<StrictMode>` at the root.
- Call the API only through the typed client generated from `api/openapi.json`.
- Change `api/openapi.json` first. Then regenerate the client and the Go wire types check.
- Follow the anti-slop lint rules.
- Do not add an `oxlint-disable` comment.
- Do not use `localStorage` or `sessionStorage`. Session state lives in the server cookie.
- Put the tenant id first in every query key that holds tenant data, and add the user id when the data belongs to one person. The same rule applies to a server-side cache key.

Enforcers:
- The oxlint config in `api/frontends/web/vite.config.ts` (anti-slop plugin, React and TypeScript rules) fails `make check`.
- `no-restricted-globals` fails on `localStorage` and `sessionStorage`.
- Cache keys: `queryKeys` in `api/frontends/web/src/client/queries.ts` puts the tenant id first. The rest: review only.
- `react/rule-suppression` is on. A disable comment for any other rule: review only.
- `Test_OpenAPI` in `api/services/app/tests/openapi_test.go` fails when the route list or wire structs differ from `api/openapi.json`.
- The CI `openapi` job regenerates the client and fails when `schema.d.ts` differs from the committed file.
- On a pull request, the same job runs `oasdiff breaking` on `api/openapi.json` from the base and the head. It fails on a breaking change.
