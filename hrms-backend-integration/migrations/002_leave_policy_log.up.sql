CREATE TABLE IF NOT EXISTS leave_policy_log (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    leave_type_id UUID REFERENCES leave_types(id) ON DELETE SET NULL,
    leave_type_code TEXT NOT NULL,
    changed_by UUID REFERENCES employees(id) ON DELETE SET NULL,
    action TEXT NOT NULL,
    old_policy JSONB,
    new_policy JSONB,
    changed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_leave_policy_log_type_changed ON leave_policy_log(leave_type_id, changed_at DESC);
