ALTER TABLE leave_policy_log
    ADD COLUMN IF NOT EXISTS event_type TEXT,
    ADD COLUMN IF NOT EXISTS change_days NUMERIC(7,2);

UPDATE leave_policy_log
SET event_type = action
WHERE event_type IS NULL;
