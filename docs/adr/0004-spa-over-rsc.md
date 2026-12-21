# 0004. React single-page app embedded in the Go binary

Status: Accepted
Date: 2026-12-20

## Context

The app is behind a login. It needs no SEO. One binary is easier to deploy than a Go server plus a Node server.

## Decision

The frontend is a single-page app, embedded in the Go binary with `//go:embed` and served at `/`.

| Part | Version |
|---|---|
| Vite+ | 1.11.1 |
| React | 19.3.1 |
| React Compiler | 1.0.0 |
| TanStack Router | 1.171.0 |
| TanStack Query | 5.108.9 |
| StyleX | 0.19.2 |
| TypeScript | 7.1.2 |
| Playwright | 1.66.1 |
| React Doctor | 0.9.23 |

- The React Compiler does the memoization. Code does not add `useMemo` for speed.
- `<StrictMode>` stays on. It double-renders and double-runs effects in development only.
- TanStack Router uses `autoCodeSplitting` and `defaultPreload: 'intent'`. Loaders prefetch Query data.
- Hashed assets get `Cache-Control: max-age=31536000, immutable`. `index.html` gets `no-cache`.
- Public marketing pages, if needed, are prerendered with `react-dom/static` or Go templates, from the same binary.

## Consequences

- No Node process in production.
- Targets are the Core Web Vitals at p75: LCP 2.5 s or less, INP 200 ms or less, CLS 0.1 or less.
- TypeScript 7.1 has a new API (`typescript/sync`, `typescript/async`, `typescript/ast`), but its main export has no `ts.factory` or printer. openapi-typescript 7.13.0 needs those, so `.pnpmfile.cjs` gives it TypeScript 5.9.3.
- Versions were bumped to the latest stable on 20 Dec 2026, checked on registry.npmjs.org. The catalog in `api/frontends/web/pnpm-workspace.yaml` is the source of truth.

## Alternatives

- React Server Components with a framework. Rejected: needs a Node server, and CVE-2025-55182 (CVSS 10, RCE in RSC) shows the extra server attack surface. The React docs recommend a framework but allow a SPA.
- htmx and Go templates. Rejected for the app screens: the screens need client state and the typed client.

## Sources

- https://react.dev/learn/creating-a-react-app
- https://react.dev/blog/2025/12/03 (CVE-2025-55182)
- https://react.dev/blog/2025/10/07/react-compiler-1 (Meta Quest Store: loads up to 12% faster, interactions more than 2.5x faster)
- InfoQ, December 2025, React Compiler results (Sanity: render time 20 to 30% lower. Wakelet: LCP 2.6 s to 2.4 s, INP 275 ms to 240 ms)
- https://react.dev/reference/react/StrictMode
- https://web.dev/articles/vitals
- https://web.dev/articles/http-cache
- https://devblogs.microsoft.com/typescript/announcing-typescript-7-0
