-- 0002_projects: the example business table, idempotency keys and RLS.

CREATE TABLE projects (
    id          uuid        PRIMARY KEY,
    tenant_id   uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    owner_id    uuid        NOT NULL REFERENCES users (id),
    name        text        NOT NULL,
    description text        NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,
    version     integer     NOT NULL DEFAULT 1
);
-- Every index starts with tenant_id. The trailing id is the cursor tiebreaker.
CREATE INDEX projects_tenant_created_idx ON projects (tenant_id, created_at DESC, id DESC);
CREATE INDEX projects_tenant_name_idx    ON projects (tenant_id, name, id);

CREATE TABLE idempotency_keys (
    tenant_id       uuid        NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    user_id         uuid        NOT NULL,
    key             text        NOT NULL,
    request_hash    bytea       NOT NULL,
    status          text        NOT NULL CHECK (status IN ('running', 'done')),
    response_status integer     NOT NULL DEFAULT 0,
    response_type   text        NOT NULL DEFAULT '',
    response_body   bytea,
    created_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, user_id, key)
);

-- Row-Level Security is the second lock behind the WHERE tenant_id filter.
-- The app sets app.tenant_id with set_config(..., true) inside each request
-- transaction. Unset means NULL, and NULL matches no row: fail closed.
-- FORCE applies the policy to the table owner too. Superusers still bypass
-- RLS, so the app must never connect as one.
ALTER TABLE projects ENABLE ROW LEVEL SECURITY;
ALTER TABLE projects FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON projects
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

ALTER TABLE idempotency_keys ENABLE ROW LEVEL SECURITY;
ALTER TABLE idempotency_keys FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON idempotency_keys
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
