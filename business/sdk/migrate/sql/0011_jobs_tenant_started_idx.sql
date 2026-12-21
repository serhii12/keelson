-- 0011_jobs_tenant_started_idx: finds when each tenant's last job started.
-- migrate:no-transaction

CREATE INDEX CONCURRENTLY IF NOT EXISTS jobs_tenant_started_idx ON jobs (tenant_id, started_at);
