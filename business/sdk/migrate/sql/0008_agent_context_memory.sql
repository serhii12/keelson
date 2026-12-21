-- 0008_agent_context_memory: the screen a run started from, notes an agent
-- keeps per person, and single-use tokens. Expand-only.

-- context is a hint from the client. The runner shows it to the model as data.
ALTER TABLE agent_runs ADD COLUMN context jsonb NOT NULL DEFAULT '{}';

-- One note per name per person. The person edits them; runs read them.
CREATE TABLE agent_memory (
    tenant_id  uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id),
    name       text        NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9_-]{0,63}$'),
    value      text        NOT NULL CHECK (char_length(value) BETWEEN 1 AND 500),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, user_id, name)
);

-- A row is a single-use token, such as an MCP confirmation, that was used. A replay is refused.
CREATE TABLE used_nonces (
    tenant_id  uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    nonce      text        NOT NULL,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, nonce)
);

ALTER TABLE agent_memory ENABLE ROW LEVEL SECURITY;
ALTER TABLE agent_memory FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON agent_memory
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE used_nonces ENABLE ROW LEVEL SECURITY;
ALTER TABLE used_nonces FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON used_nonces
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
