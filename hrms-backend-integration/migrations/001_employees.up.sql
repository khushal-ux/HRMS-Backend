
-- Employee identity and onboarding profile table.

CREATE TABLE IF NOT EXISTS employees (
    id UUID PRIMARY KEY,

    -- Primary Information
    first_name VARCHAR(100),
    last_name VARCHAR(100),
    date_of_birth DATE,
    gender VARCHAR(30),
    blood_group VARCHAR(20),

    -- Contact Information
    personal_email VARCHAR(255),
    mobile_no VARCHAR(20),
    work_no VARCHAR(20),

    -- Employee Relations
    employee_relations JSONB NOT NULL DEFAULT '{}'::jsonb,

    -- Timestamps
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
