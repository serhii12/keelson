# 0003. OpenAPI 3.1 as the API contract

Status: Accepted
Date: 2026-12-20

## Context

The Go server and the TypeScript client must agree on routes and types. A hand-written client drifts from the server without warning.

## Decision

`api/openapi.json` (OpenAPI 3.1) is the contract. We write the spec first.

- The TypeScript types come from openapi-typescript 7.13.0. The client is openapi-fetch 0.17.0.
- A Go drift test compares the route inventory and the wire structs with the spec.
- CI regenerates the client and runs `git diff --exit-code`.
- oasdiff v1.46.0 fails CI on a breaking change.

## Consequences

- Any HTTP client in any language can use the API.
- The Go handlers stay hand-written. The drift test, not a generator, keeps them in line.
- openapi-typescript is in maintenance mode, as its README says. Hey API (`@hey-api/openapi-ts` 0.99.0) is the active candidate, but it is still 0.x. We will move when it reaches 1.0, with a new ADR.

## Alternatives

- ConnectRPC (connect-go v1.21.1, connect-es 2.4.2). Kept as the opt-in for streaming or for many client languages. Not the default, because plain JSON over HTTP is easier to debug and cache.
- oapi-codegen v2.9.0 strict server. Kept as the upgrade path if hand-written handlers drift too often.
- go-swagger. Rejected: OpenAPI 2.0 only.
- Twirp. Rejected: no release since 2022.

## Sources

- https://github.com/openapi-ts/openapi-typescript
- https://github.com/hey-api/openapi-ts
- https://connectrpc.com/
- https://github.com/oapi-codegen/oapi-codegen
- https://github.com/oasdiff/oasdiff
