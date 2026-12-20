CREATE TABLE IF NOT EXISTS leave_holidays (
    holiday_date DATE PRIMARY KEY,
    name TEXT NOT NULL DEFAULT ''
);

ALTER TABLE leave_requests
    ADD COLUMN IF NOT EXISTS notify_ids UUID[] NOT NULL DEFAULT '{}';
