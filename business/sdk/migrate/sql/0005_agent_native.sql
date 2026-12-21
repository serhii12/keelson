-- 0005_agent_native: who acted on each audit row, run scopes, error codes
-- and cost, and a monthly token budget per tenant. Expand-only.

ALTER TABLE audit_events ADD COLUMN actor_kind text NOT NULL DEFAULT 'human'
    CHECK (actor_kind IN ('human', 'agent', 'service'));
ALTER TABLE audit_events ADD COLUMN client_id text NOT NULL DEFAULT '';
ALTER TABLE audit_events ADD COLUMN agent_run_id uuid;

-- scopes are the starting user's scopes. Old runs get none, so their tools fail closed.
ALTER TABLE agent_runs ADD COLUMN scopes text[] NOT NULL DEFAULT '{}';
ALTER TABLE agent_runs ADD COLUMN client_id text NOT NULL DEFAULT '';
ALTER TABLE agent_runs ADD COLUMN error_code text NOT NULL DEFAULT '';
ALTER TABLE agent_runs ADD COLUMN cost_micros bigint NOT NULL DEFAULT 0;

-- No row means no cap. Operators set it; the runner reads it before each turn.
CREATE TABLE agent_budgets (
    tenant_id      uuid        PRIMARY KEY REFERENCES tenants (id) ON DELETE CASCADE,
    monthly_tokens bigint      NOT NULL CHECK (monthly_tokens >= 0),
    updated_at     timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE agent_budgets ENABLE ROW LEVEL SECURITY;
ALTER TABLE agent_budgets FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON agent_budgets
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
