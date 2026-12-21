-- 0003_jobs: a Postgres job queue and webhook dedupe. No Redis.

CREATE TABLE jobs (
    id            uuid        PRIMARY KEY,
    tenant_id     uuid,
    kind          text        NOT NULL,
    payload       jsonb       NOT NULL DEFAULT '{}',
    status        text        NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'done', 'dead')),
    attempts      integer     NOT NULL DEFAULT 0,
    max_attempts  integer     NOT NULL DEFAULT 10,
    run_at        timestamptz NOT NULL DEFAULT now(),
    scheduled_for timestamptz,
    locked_at     timestamptz,
    last_error    text        NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    -- A cron slot is a unique row. Any number of schedulers can insert it;
    -- ON CONFLICT DO NOTHING keeps exactly one. NULLs never conflict.
    UNIQUE (kind, scheduled_for)
);
CREATE INDEX jobs_claim_idx ON jobs (run_at) WHERE status = 'queued';
CREATE INDEX jobs_running_idx ON jobs (locked_at) WHERE status = 'running';

CREATE TABLE webhook_events (
    source      text        NOT NULL,
    event_id    text        NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (source, event_id)
);
