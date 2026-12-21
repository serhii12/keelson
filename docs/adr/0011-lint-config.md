# 0011. Lint configuration

Status: Accepted
Date: 2026-12-20

## Context

A prompt rule fails when the agent does not read it. A lint rule fails the build every time.

## Decision

Go uses golangci-lint v2.16 with:

- errcheck, govet (all analyzers except fieldalignment), staticcheck, revive, gosec
- errorlint, exhaustive, nilnil, nilerr
- bodyclose, sqlclosecheck, rowserrcheck, noctx, contextcheck, containedctx
- gocritic, unparam, usestdlibvars, perfsprint, modernize
- depguard: layer rules and banned libraries
- forbidigo: `fmt.Print*`, `log.Fatal*`, `panic`, `os.Exit` outside `main`, `time.Sleep` in tests, and SQL calls on the pool or a transaction in `app/domain`
- sloglint, paralleltest, tparallel, thelper, nolintlint, unqueryvet
- formatters: gofumpt and goimports

govulncheck runs in text mode as the gate. With `-json` it exits 0 even when it finds a vulnerability.

TypeScript uses oxlint with the anti-slop plugin (18 rules), plus `react/rules-of-hooks`, `typescript/switch-exhaustiveness-check`, `no-unnecessary-condition`, `strict-boolean-expressions`, the `no-unsafe-*` rules and `react/rule-suppression`.

## Consequences

- Some rules need a `//nolint:<linter> // <reason>` line. nolintlint fails on a directive without a linter name or reason.
- The web code has no disable comments.

## Alternatives

- golangci-lint defaults only. Rejected: they miss layer rules, SQL row checks and context misuse.
- wrapcheck. Rejected on 20 Dec 2026: it reported 254 returns, most of them pass-through returns inside one package or in test helpers, where a wrap only repeats the caller's own context. Errors get a `%w` wrap with the package name where they leave a store or a business method, and errorlint catches comparisons that a wrap would break. Review checks the rest.
- ESLint. Rejected: oxlint is faster and Vite+ includes it.

## Sources

- https://golangci-lint.run/
- https://go.dev/doc/security/vuln/
- https://oxc.rs/docs/guide/usage/linter
- https://github.com/dmmulroy/anti-slop
