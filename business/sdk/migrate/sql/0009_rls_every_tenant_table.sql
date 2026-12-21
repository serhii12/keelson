-- 0009_rls_every_tenant_table: Row-Level Security on memberships,
-- audit_events and jobs, the last tables with tenant_id that had none.
-- Expand-only. ADR 0019 explains the scopes.
--
-- Each scope is set with set_config(..., true) for one transaction:
--   app.tenant_id         one tenant. Every request and job handler.
--   app.user_id           one person's own memberships in every tenant,
--                         read only. Sign-in and bearer auth use it before
--                         the tenant is known.
--   app.platform = 'on'   the job worker, the scheduler and the expiry
--                         sweeps. Only business/sdk/jobs, idem and nonce
--                         may set it.
-- sessions keeps no RLS. ADR 0019 says why.

ALTER TABLE memberships ENABLE ROW LEVEL SECURITY;
ALTER TABLE memberships FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON memberships
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
CREATE POLICY own_memberships ON memberships FOR SELECT
    USING (user_id = NULLIF(current_setting('app.user_id', true), '')::uuid);

ALTER TABLE audit_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_events FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON audit_events
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
-- A refused sign-in has no tenant yet. Any scope may record one, and no
-- app scope reads it back.
CREATE POLICY tenantless_insert ON audit_events FOR INSERT
    WITH CHECK (tenant_id IS NULL);

ALTER TABLE jobs ENABLE ROW LEVEL SECURITY;
ALTER TABLE jobs FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON jobs
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);
CREATE POLICY platform ON jobs
    USING (current_setting('app.platform', true) = 'on')
    WITH CHECK (current_setting('app.platform', true) = 'on');

-- The expiry sweeps read and delete expired rows of every tenant.
CREATE POLICY platform_sweep ON idempotency_keys FOR SELECT
    USING (current_setting('app.platform', true) = 'on');
CREATE POLICY platform_delete ON idempotency_keys FOR DELETE
    USING (current_setting('app.platform', true) = 'on');
CREATE POLICY platform_sweep ON used_nonces FOR SELECT
    USING (current_setting('app.platform', true) = 'on');
CREATE POLICY platform_delete ON used_nonces FOR DELETE
    USING (current_setting('app.platform', true) = 'on');
