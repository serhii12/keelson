-- 0007_audit_subject: the object an audit event changed, such as the user
-- whose membership changed. Empty when the action itself names it.
ALTER TABLE audit_events ADD COLUMN subject text NOT NULL DEFAULT '';
