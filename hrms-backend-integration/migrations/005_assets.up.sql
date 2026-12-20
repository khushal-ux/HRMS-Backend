-- Asset inventory and employee assignments used by onboarding asset acknowledgements.
CREATE TABLE IF NOT EXISTS asset_inventory (
    id UUID PRIMARY KEY,
    asset_code VARCHAR(80) NOT NULL UNIQUE,
    asset_type VARCHAR(80) NOT NULL,
    asset_name VARCHAR(200) NOT NULL
);

CREATE TABLE IF NOT EXISTS asset_assignments (
    id UUID PRIMARY KEY,
    employee_id UUID NOT NULL REFERENCES employees(id) ON DELETE CASCADE,
    asset_id UUID NOT NULL REFERENCES asset_inventory(id),
    assigned_on TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    acknowledgement_status VARCHAR(20) NOT NULL DEFAULT 'PENDING'
        CHECK (acknowledgement_status IN ('PENDING', 'ACKNOWLEDGED')),
    acknowledged_at TIMESTAMPTZ,
    condition_at_assignment TEXT NOT NULL DEFAULT '',
    is_active BOOLEAN NOT NULL DEFAULT TRUE
);
CREATE INDEX IF NOT EXISTS idx_asset_assignments_employee_active_assigned
    ON asset_assignments (employee_id, is_active, assigned_on DESC);

