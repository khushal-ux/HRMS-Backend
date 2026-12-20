CREATE TABLE IF NOT EXISTS leave_balances (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    employee_id UUID NOT NULL REFERENCES employees(id) ON DELETE CASCADE,
    leave_type_id UUID NOT NULL REFERENCES leave_types(id),
    year INTEGER NOT NULL CHECK (year BETWEEN 1900 AND 9999),
    allocated NUMERIC(7,2) NOT NULL DEFAULT 0 CHECK (allocated >= 0),
    carry_forward NUMERIC(7,2) NOT NULL DEFAULT 0 CHECK (carry_forward >= 0),
    used NUMERIC(7,2) NOT NULL DEFAULT 0 CHECK (used >= 0),
    pending NUMERIC(7,2) NOT NULL DEFAULT 0 CHECK (pending >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(employee_id, leave_type_id, year)
);
CREATE INDEX IF NOT EXISTS idx_leave_balances_employee_type_year ON leave_balances(employee_id, leave_type_id, year);
