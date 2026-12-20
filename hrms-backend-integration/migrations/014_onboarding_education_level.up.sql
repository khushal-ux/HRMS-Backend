ALTER TABLE employee_education
    ADD COLUMN IF NOT EXISTS education_level VARCHAR(32) NOT NULL DEFAULT 'other'
    CHECK (education_level IN (
        'high-school',
        'senior-secondary',
        'diploma',
        'undergraduate',
        'postgraduate',
        'doctorate',
        'other'
    ));
