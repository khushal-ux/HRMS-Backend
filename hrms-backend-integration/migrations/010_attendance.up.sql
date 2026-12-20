-- 010_attendance.up.sql
-- Attendance logs, partial-day requests, and regularization requests.

CREATE TABLE IF NOT EXISTS attendance_logs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    employee_id UUID NOT NULL REFERENCES employees(id) ON DELETE CASCADE,
    log_date DATE NOT NULL,
    clock_in TIMESTAMPTZ,
    clock_out TIMESTAMPTZ,
    total_hours NUMERIC(5,2) NOT NULL DEFAULT 0,
    status VARCHAR(20) NOT NULL DEFAULT 'PRESENT',
    sessions JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (employee_id, log_date)
);
CREATE INDEX IF NOT EXISTS idx_attendance_logs_employee_date ON attendance_logs(employee_id, log_date DESC);

CREATE TABLE IF NOT EXISTS attendance_partial_day_requests (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    employee_id UUID NOT NULL REFERENCES employees(id) ON DELETE CASCADE,
    request_date DATE NOT NULL,
    absence_type VARCHAR(30) NOT NULL,
    start_time VARCHAR(10) NOT NULL,
    end_time VARCHAR(10) NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    status VARCHAR(20) NOT NULL DEFAULT 'PENDING',
    reviewed_by UUID REFERENCES employees(id) ON DELETE SET NULL,
    rejection_reason TEXT,
    reviewed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_partial_day_employee_date ON attendance_partial_day_requests(employee_id, request_date DESC);

CREATE TABLE IF NOT EXISTS attendance_regularization_requests (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    employee_id UUID NOT NULL REFERENCES employees(id) ON DELETE CASCADE,
    request_date DATE NOT NULL,
    reg_type VARCHAR(20) NOT NULL,
    proposed_clock_in TEXT,
    proposed_clock_out TEXT,
    note TEXT NOT NULL DEFAULT '',
    rm_status VARCHAR(20) NOT NULL DEFAULT 'PENDING',
    rm_actor_id UUID REFERENCES employees(id) ON DELETE SET NULL,
    rm_acted_at TIMESTAMPTZ,
    dlm_status VARCHAR(20) NOT NULL DEFAULT 'NOT_REQUIRED',
    dlm_actor_id UUID REFERENCES employees(id) ON DELETE SET NULL,
    dlm_acted_at TIMESTAMPTZ,
    overall_status VARCHAR(20) NOT NULL DEFAULT 'PENDING_RM',
    rejection_reason TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_regularization_employee_date ON attendance_regularization_requests(employee_id, request_date DESC);
