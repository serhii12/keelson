-- 0012_jobs_tenant_due_idx: finds the oldest due job of one tenant.
-- migrate:no-transaction

CREATE INDEX CONCURRENTLY IF NOT EXISTS jobs_tenant_due_idx ON jobs (tenant_id, run_at) WHERE status = 'queued';
