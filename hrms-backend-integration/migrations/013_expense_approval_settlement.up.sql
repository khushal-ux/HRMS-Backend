ALTER TABLE expense_claims
    ADD COLUMN IF NOT EXISTS rm_id UUID REFERENCES employees(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS finance_user_id UUID REFERENCES employees(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS overall_status TEXT NOT NULL DEFAULT 'PENDING',
    ADD COLUMN IF NOT EXISTS payment_status TEXT NOT NULL DEFAULT 'UNPAID';

UPDATE expense_claims SET overall_status = status::text
WHERE overall_status = 'PENDING' AND status <> 'DRAFT';
UPDATE expense_claims SET payment_status = 'PAID' WHERE status = 'PAID';
UPDATE expense_claims ec SET rm_id = e.manager_id
FROM employees e WHERE ec.employee_id = e.id AND ec.rm_id IS NULL;

ALTER TABLE expense_advances
    ADD COLUMN IF NOT EXISTS rm_id UUID REFERENCES employees(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS rm_status TEXT NOT NULL DEFAULT 'PENDING',
    ADD COLUMN IF NOT EXISTS finance_status TEXT NOT NULL DEFAULT 'PENDING',
    ADD COLUMN IF NOT EXISTS finance_user_id UUID REFERENCES employees(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS approved_amount_inr NUMERIC(14,2) NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS settled_amount_inr NUMERIC(14,2) NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS settlement_claim_id UUID REFERENCES expense_claims(id) ON DELETE SET NULL;

UPDATE expense_advances SET approved_amount_inr = amount WHERE approved_amount_inr = 0;
UPDATE expense_advances ea SET rm_id = e.manager_id
FROM employees e WHERE ea.employee_id=e.id AND ea.rm_id IS NULL;

ALTER TYPE expense_advance_status ADD VALUE IF NOT EXISTS 'PARTIALLY_SETTLED';

ALTER TABLE expense_items
    ADD COLUMN IF NOT EXISTS amount_inr NUMERIC(14,2)
    GENERATED ALWAYS AS (ROUND(amount_original * exchange_rate, 2)) STORED;
