CREATE TYPE leave_status AS ENUM('PENDING','APPROVED','REJECTED','CANCELLED');
CREATE TYPE half_day_session AS ENUM('FIRST_HALF','SECOND_HALF');
CREATE TABLE leave_requests (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    employee_id UUID NOT NULL REFERENCES employees(id) ON DELETE CASCADE,
    leave_type_id UUID NOT NULL REFERENCES leave_types(id),
    from_date DATE NOT NULL,
    to_date DATE NOT NULL,
    days NUMERIC(5,2) NOT NULL CHECK (days > 0),
    is_half_day BOOLEAN NOT NULL DEFAULT FALSE,
    half_day_session half_day_session,
    reason TEXT NOT NULL DEFAULT '',
    status leave_status NOT NULL DEFAULT 'PENDING',
    reviewer_id UUID REFERENCES employees(id) ON DELETE SET NULL,
    reviewed_at TIMESTAMPTZ,
    review_comment TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (to_date >= from_date),
    CHECK ((is_half_day AND half_day_session IS NOT NULL) OR (NOT is_half_day AND half_day_session IS NULL))
);
CREATE INDEX idx_leave_requests_employee_dates ON leave_requests(employee_id, from_date, to_date);
CREATE INDEX idx_leave_requests_employee_status_created ON leave_requests(employee_id, status, created_at DESC);
