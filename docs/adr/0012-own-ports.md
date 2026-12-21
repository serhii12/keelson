# 0012. Small own ports in place of portability layers

Status: Accepted. The LLM line is replaced by ADR 0013.
Date: 2026-12-20

## Context

The app must be able to move between clouds and databases. A general portability library adds a large surface and hides the features we need.

## Decision

- Each business domain defines a small `Storer` interface. The Postgres adapter lives in `stores/*db`.
- When a second adapter for a port appears, add a contract test suite for that port (`storertest`) and run it against both adapters.
- Blob storage and LLM calls get their own small interfaces (`blob.Store`, `llm.Model`) when we need them. Adapters wrap official SDKs: the S3 API subset, anthropic-sdk-go/v2 v2.25.0, openai-go/v3 v3.111.0.
- The job queue stays Postgres-only (ADR 0007).

## Consequences

- An interface has only the methods that we call.
- Each new adapter is new code, but small.
- R2 and Hetzner Object Storage support only part of the S3 API. The blob port uses only what both support.

## Alternatives

- Go CDK v0.51.0. Rejected: its README still says alpha.
- LangChainGo v0.1.18. Rejected: before 1.0.
- Genkit Go v1.15.0. Kept as an option if we need its flows.

## Sources

- https://martinfowler.com/articles/oss-lockin.html
- https://github.com/google/go-cloud
- https://github.com/anthropics/anthropic-sdk-go
- https://github.com/openai/openai-go
- https://github.com/tmc/langchaingo
- https://github.com/firebase/genkit
