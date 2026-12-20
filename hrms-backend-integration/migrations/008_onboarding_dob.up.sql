-- Ensure the onboarding DOB column exists across both fresh and pre-existing schemas.
ALTER TABLE employees
    ADD COLUMN IF NOT EXISTS dob DATE;

-- Older schemas may have used date_of_birth. Copy it when present, but do not
-- make the migration depend on that legacy column existing.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = 'employees'
          AND column_name = 'date_of_birth'
    ) THEN
        EXECUTE 'UPDATE employees SET dob = date_of_birth WHERE dob IS NULL AND date_of_birth IS NOT NULL';
    END IF;
END
$$;
