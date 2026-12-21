-- 0006_webhooks_feedback: outbound webhook subscriptions and feedback on agent runs. Expand-only.

-- secret is sealed with AES-GCM under APP_KEY and bound to the row id. The
-- plain secret leaves the server once, in the create response.
CREATE TABLE webhook_subscriptions (
    id         uuid        PRIMARY KEY,
    tenant_id  uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    url        text        NOT NULL,
    secret     bytea       NOT NULL,
    events     text[]      NOT NULL,
    created_by uuid        NOT NULL REFERENCES users (id),
    created_at timestamptz NOT NULL
);
CREATE INDEX webhook_subscriptions_tenant_idx ON webhook_subscriptions (tenant_id, created_at DESC, id DESC);

-- One rating per person per run. A new rating replaces the old one.
CREATE TABLE agent_feedback (
    tenant_id        uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    run_id           uuid        NOT NULL REFERENCES agent_runs (id) ON DELETE CASCADE,
    user_id          uuid        NOT NULL REFERENCES users (id),
    rating           text        NOT NULL CHECK (rating IN ('up', 'down')),
    comment          text        NOT NULL DEFAULT '',
    corrected_output text        NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL,
    updated_at       timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, run_id, user_id)
);

ALTER TABLE webhook_subscriptions ENABLE ROW LEVEL SECURITY;
ALTER TABLE webhook_subscriptions FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON webhook_subscriptions
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE agent_feedback ENABLE ROW LEVEL SECURITY;
ALTER TABLE agent_feedback FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON agent_feedback
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
