-- 0013_idempotent_replay_headers: a replayed answer keeps Location and
-- ETag. Expand-only.

ALTER TABLE idempotency_keys ADD COLUMN response_headers jsonb NOT NULL DEFAULT '{}';
