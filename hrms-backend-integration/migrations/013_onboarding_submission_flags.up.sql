-- Distinguish onboarding answers from older employee-directory or seed values.
ALTER TABLE employees
    ADD COLUMN IF NOT EXISTS onboarding_primary_submitted BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS onboarding_contact_submitted BOOLEAN NOT NULL DEFAULT FALSE;
