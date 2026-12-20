CREATE TYPE expense_advance_status AS ENUM ('PENDING','APPROVED','REJECTED','DISBURSED','SETTLED','CANCELLED');
CREATE TABLE expense_advances (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    employee_id UUID NOT NULL REFERENCES employees(id) ON DELETE CASCADE,
    claim_id UUID REFERENCES expense_claims(id) ON DELETE SET NULL,
    status expense_advance_status NOT NULL DEFAULT 'PENDING',
    currency CHAR(3) NOT NULL,
    amount NUMERIC(14,2) NOT NULL CHECK (amount > 0),
    purpose TEXT NOT NULL,
    requested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    approved_by UUID REFERENCES employees(id) ON DELETE SET NULL,
    approved_at TIMESTAMPTZ,
    disbursed_at TIMESTAMPTZ,
    settlement_deadline DATE NOT NULL,
    settled_at TIMESTAMPTZ,
    settlement_comment TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_expense_advances_employee_status_deadline ON expense_advances(employee_id,status,settlement_deadline);
