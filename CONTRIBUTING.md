# Contributing

Thank you for helping. Read this page before you open a pull request.

## First steps

1. Fork and clone the repository.
2. Run `make setup`.
3. Run `make check`.

`make check` must pass before you push.

## Code rules

- A comment says why. It never says what the code does.
- Keep comments brief. Do not put rule numbers in comments.
- Write comments only for code that is not obvious.
- Each interface and exported type gets one short doc line.
- Follow the layering in `docs/architecture.md`.
- A new capability starts as an action in the registry.
- Record a changed decision in a new ADR under `docs/adr`.

## Test rules

- Keep a test only if it can find a real defect.
- You must be able to name that defect in one line.
- Name a test for the behavior that it checks.
- Do not add snapshot tests, render-only tests or mock-heavy tests.
- Never delete authorization, tenancy, privacy, migration or concurrency tests.

See `docs/testing.md` for the full policy.

## Pull requests

- Keep each pull request small and on one topic.
- Fill in the pull request template.
- CI must pass. Do not retry a failed run to get a pass.
- Do not skip a test or a check to make CI pass.
- Update the docs when behavior changes.

## Security

Do not report vulnerabilities in issues. Follow `SECURITY.md`.

## License

You contribute under the Apache License 2.0, as stated in `LICENSE`.

## Conduct

Follow `CODE_OF_CONDUCT.md`.
