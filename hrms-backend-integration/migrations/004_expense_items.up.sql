CREATE TABLE expense_items (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    employee_id UUID NOT NULL REFERENCES employees(id) ON DELETE CASCADE,
    claim_id UUID REFERENCES expense_claims(id) ON DELETE SET NULL,
    category_id UUID NOT NULL REFERENCES expense_categories(id),
    title TEXT NOT NULL,
    expense_date DATE NOT NULL,
    currency CHAR(3) NOT NULL,
    amount_original NUMERIC(14,2) NOT NULL CHECK (amount_original > 0),
    exchange_rate NUMERIC(14,6) NOT NULL CHECK (exchange_rate > 0),
    amount_base NUMERIC(14,2) GENERATED ALWAYS AS (ROUND(amount_original * exchange_rate, 2)) STORED,
    comment TEXT NOT NULL DEFAULT '',
    status expense_claim_status NOT NULL DEFAULT 'DRAFT',
    receipt_url TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_expense_items_employee_status_claim ON expense_items(employee_id,status,claim_id);
CREATE INDEX idx_expense_items_category ON expense_items(category_id);
