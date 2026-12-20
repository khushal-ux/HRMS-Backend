CREATE TABLE IF NOT EXISTS leave_types (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    annual_allowance NUMERIC(6,2) NOT NULL DEFAULT 0 CHECK (annual_allowance >= 0),
    carry_forward BOOLEAN NOT NULL DEFAULT FALSE,
    max_carry_forward NUMERIC(6,2) NOT NULL DEFAULT 0 CHECK (max_carry_forward >= 0),
    requires_document BOOLEAN NOT NULL DEFAULT FALSE,
    min_notice_days INTEGER NOT NULL DEFAULT 0 CHECK (min_notice_days >= 0),
    max_consecutive_days INTEGER NOT NULL DEFAULT 0 CHECK (max_consecutive_days >= 0),
    paid BOOLEAN NOT NULL DEFAULT TRUE,
    active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
