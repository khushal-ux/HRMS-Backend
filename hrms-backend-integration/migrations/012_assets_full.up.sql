-- 012_assets_full.up.sql
-- Extends asset_inventory with full asset metadata and adds asset_maintenance_logs.

ALTER TABLE asset_inventory
    ADD COLUMN IF NOT EXISTS brand VARCHAR(100) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS model VARCHAR(120) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS serial_number VARCHAR(120) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS purchase_date DATE,
    ADD COLUMN IF NOT EXISTS purchase_cost NUMERIC(14,2) NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS warranty_until DATE,
    ADD COLUMN IF NOT EXISTS condition VARCHAR(30) NOT NULL DEFAULT 'Good',
    ADD COLUMN IF NOT EXISTS status VARCHAR(30) NOT NULL DEFAULT 'Available',
    ADD COLUMN IF NOT EXISTS notes TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS history JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW();

UPDATE asset_inventory ai
SET status = 'Assigned'
WHERE EXISTS (
    SELECT 1 FROM asset_assignments aa WHERE aa.asset_id = ai.id AND aa.is_active = true
);

CREATE TABLE IF NOT EXISTS asset_maintenance_logs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    asset_id UUID NOT NULL REFERENCES asset_inventory(id) ON DELETE CASCADE,
    maintenance_type VARCHAR(30) NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    sent_for_repair_at DATE NOT NULL,
    vendor VARCHAR(200) NOT NULL DEFAULT '',
    status VARCHAR(30) NOT NULL DEFAULT 'IN_PROGRESS',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_asset_maintenance_asset ON asset_maintenance_logs(asset_id, created_at DESC);
