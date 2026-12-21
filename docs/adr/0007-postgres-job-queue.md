# 0007. Postgres job queue

Status: Accepted
Date: 2026-12-20

## Context

A write often needs follow-up work. With a separate broker, a crash between the commit and the publish loses the job. A publish before a rollback runs a job for a write that does not exist.

## Decision

Jobs live in a `jobs` table in the app database.

- `jobs.Enqueue` takes the request transaction, so the job commits or rolls back with the write.
- Workers claim with `FOR UPDATE SKIP LOCKED`.
- A failed job retries with backoff. It becomes dead after `max_attempts`.
- A reaper frees jobs whose worker died.
- Cron jobs use a unique slot `(kind, scheduled_for)` with `ON CONFLICT DO NOTHING`, so two app containers never run the same slot twice.
- Each job handler opens its own tenant transaction.

## Consequences

- No broker to run, back up or secure.
- Throughput is bounded by Postgres. That is enough for this size.
- The queue is Postgres-only. `SKIP LOCKED` is not portable.

## Alternatives

- River. Rejected for now: one more dependency for features we do not use. River calls its SQLite driver experimental, so it would not make the queue portable either.
- Redis or a cloud queue. Rejected: a second system and no shared transaction.

## Sources

- https://www.postgresql.org/docs/current/sql-select.html#SQL-FOR-UPDATE-SHARE
- https://riverqueue.com/docs
