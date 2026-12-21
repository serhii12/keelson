-- 0004_agents: agent runs, the messages of each turn, and tool calls that wait for approval.

CREATE TABLE agent_runs (
    id                uuid        PRIMARY KEY,
    tenant_id         uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    user_id           uuid        NOT NULL REFERENCES users (id),
    agent             text        NOT NULL,
    status            text        NOT NULL CHECK (status IN ('queued', 'running', 'waiting_approval', 'done', 'failed', 'canceled')),
    input             text        NOT NULL,
    output            text        NOT NULL DEFAULT '',
    error             text        NOT NULL DEFAULT '',
    turns             integer     NOT NULL DEFAULT 0,
    input_tokens      integer     NOT NULL DEFAULT 0,
    output_tokens     integer     NOT NULL DEFAULT 0,
    cache_read_tokens integer     NOT NULL DEFAULT 0,
    compactions       integer     NOT NULL DEFAULT 0,
    created_at        timestamptz NOT NULL,
    updated_at        timestamptz NOT NULL
);
CREATE INDEX agent_runs_tenant_created_idx ON agent_runs (tenant_id, created_at DESC, id DESC);

-- The full history stays here. Compaction changes only what the model sees.
CREATE TABLE agent_messages (
    tenant_id  uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    run_id     uuid        NOT NULL REFERENCES agent_runs (id) ON DELETE CASCADE,
    seq        integer     NOT NULL,
    role       text        NOT NULL CHECK (role IN ('user', 'assistant', 'tool')),
    content    jsonb       NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, run_id, seq)
);

-- applied is true once a later turn has stored the tool result.
CREATE TABLE agent_approvals (
    id           uuid        PRIMARY KEY,
    tenant_id    uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    run_id       uuid        NOT NULL REFERENCES agent_runs (id) ON DELETE CASCADE,
    tool_call_id text        NOT NULL,
    tool         text        NOT NULL,
    arguments    jsonb       NOT NULL,
    status       text        NOT NULL CHECK (status IN ('pending', 'approved', 'denied')),
    decided_by   uuid        REFERENCES users (id),
    decided_at   timestamptz,
    applied      boolean     NOT NULL DEFAULT false,
    created_at   timestamptz NOT NULL
);
CREATE INDEX agent_approvals_tenant_run_idx ON agent_approvals (tenant_id, run_id);

ALTER TABLE agent_runs ENABLE ROW LEVEL SECURITY;
ALTER TABLE agent_runs FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON agent_runs
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE agent_messages ENABLE ROW LEVEL SECURITY;
ALTER TABLE agent_messages FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON agent_messages
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE agent_approvals ENABLE ROW LEVEL SECURITY;
ALTER TABLE agent_approvals FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON agent_approvals
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
