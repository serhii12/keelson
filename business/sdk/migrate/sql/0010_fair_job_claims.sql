-- 0010_fair_job_claims: tenants with due jobs take turns. The worker serves
-- first the tenant whose last job started longest ago, so one tenant's
-- backlog cannot stall the others. started_at stays after the job ends.
-- Expand-only. The indexes follow in their own files, because CONCURRENTLY
-- cannot run in a transaction.

ALTER TABLE jobs ADD COLUMN started_at timestamptz;
