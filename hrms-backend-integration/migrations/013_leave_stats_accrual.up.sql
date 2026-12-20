ALTER TABLE leave_types
    ADD COLUMN IF NOT EXISTS is_quarterly BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS quarterly_quota NUMERIC(7,2) NOT NULL DEFAULT 0 CHECK (quarterly_quota >= 0);

ALTER TABLE leave_policy_log
    ADD COLUMN IF NOT EXISTS balance_after NUMERIC(7,2) NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS leave_accrual_runs (
    year INTEGER NOT NULL,
    quarter INTEGER NOT NULL CHECK (quarter BETWEEN 1 AND 4),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (year, quarter)
);
