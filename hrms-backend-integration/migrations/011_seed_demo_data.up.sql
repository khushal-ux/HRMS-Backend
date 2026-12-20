-- 011_seed_demo_data.up.sql
-- Seeds demo employees (password: Welcome@123), holidays, leave balances, and sample assets.

INSERT INTO employees (
    id, employee_code, first_name, last_name, email, personal_email, mobile_no,
    password_hash, role, employment_context_role, department, designation,
    employment_type, joining_date, location, status
) VALUES
    ('10000000-0000-4000-8000-000000001001', 'EMP-1001', 'Aarav', 'Sharma', 'aarav.sharma@example.com', 'aarav.sharma@example.com', '+91-9000001001', '$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu', 'HR Manager', 'HR_ADMIN', 'Human Resources', 'HR Manager', 'Full-time', '2022-04-11', 'Chandigarh', 'Active'),
    ('10000000-0000-4000-8000-000000001002', 'EMP-1002', 'Priya', 'Verma', 'priya.verma@example.com', 'priya.verma@example.com', '+91-9000001002', '$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu', 'Employee', 'EMPLOYEE', 'Engineering', 'Frontend Developer', 'Full-time', '2023-01-16', 'Mohali', 'Active'),
    ('10000000-0000-4000-8000-000000001003', 'EMP-1003', 'Kabir', 'Singh', 'kabir.singh@example.com', 'kabir.singh@example.com', '+91-9000001003', '$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu', 'Employee', 'EMPLOYEE', 'Engineering', 'Backend Developer', 'Full-time', '2023-06-05', 'Chandigarh', 'Active'),
    ('10000000-0000-4000-8000-000000001004', 'EMP-1004', 'Ananya', 'Gupta', 'ananya.gupta@example.com', 'ananya.gupta@example.com', '+91-9000001004', '$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu', 'Employee', 'EMPLOYEE', 'Finance', 'Finance Associate', 'Full-time', '2021-09-20', 'Panchkula', 'Active'),
    ('10000000-0000-4000-8000-000000001005', 'EMP-1005', 'Rohan', 'Mehta', 'rohan.mehta@example.com', 'rohan.mehta@example.com', '+91-9000001005', '$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu', 'Employee', 'EMPLOYEE', 'Sales', 'Sales Executive', 'Full-time', '2024-02-12', 'Delhi', 'Active'),
    ('10000000-0000-4000-8000-000000001006', 'EMP-1006', 'Meera', 'Nair', 'meera.nair@example.com', 'meera.nair@example.com', '+91-9000001006', '$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu', 'Manager', 'EMPLOYEE', 'Engineering', 'Engineering Lead', 'Full-time', '2020-11-02', 'Bengaluru', 'Active'),
    ('10000000-0000-4000-8000-000000001007', 'EMP-1007', 'Ishaan', 'Kapoor', 'ishaan.kapoor@example.com', 'ishaan.kapoor@example.com', '+91-9000001007', '$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu', 'Employee', 'EMPLOYEE', 'Design', 'UI/UX Designer', 'Contract', '2024-07-01', 'Remote', 'Active'),
    ('10000000-0000-4000-8000-000000001008', 'EMP-1008', 'Sara', 'Khan', 'sara.khan@example.com', 'sara.khan@example.com', '+91-9000001008', '$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu', 'Employee', 'EMPLOYEE', 'Marketing', 'Marketing Specialist', 'Full-time', '2022-08-22', 'Delhi', 'On Leave'),
    ('10000000-0000-4000-8000-000000001009', 'EMP-1009', 'Dev', 'Patel', 'dev.patel@example.com', 'dev.patel@example.com', '+91-9000001009', '$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu', 'Employee', 'EMPLOYEE', 'Operations', 'Operations Analyst', 'Intern', '2025-01-06', 'Ahmedabad', 'Active'),
    ('10000000-0000-4000-8000-000000001010', 'EMP-1010', 'Nisha', 'Reddy', 'nisha.reddy@example.com', 'nisha.reddy@example.com', '+91-9000001010', '$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu', 'Employee', 'EMPLOYEE', 'Customer Support', 'Support Associate', 'Part-time', '2023-10-09', 'Hyderabad', 'Inactive'),
    ('10000000-0000-4000-8000-000000001011', 'EMP-1011', 'Sanjay', 'Rao', 'sanjay.rao@example.com', 'sanjay.rao@example.com', '+91-9000001011', '$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu', 'Manager', 'EMPLOYEE', 'Operations', 'Operations Manager', 'Full-time', '2021-05-10', 'Chandigarh', 'Active'),
    ('10000000-0000-4000-8000-000000001012', 'EMP-1012', 'Arjun', 'Malhotra', 'arjun.malhotra@example.com', 'arjun.malhotra@example.com', '+91-9000001012', '$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu', 'Admin', 'HR_ADMIN', 'Executive', 'Managing Director', 'Full-time', '2019-01-07', 'Chandigarh', 'Active'),
    ('10000000-0000-4000-8000-000000001013', 'EMP-1013', 'Vikram', 'Kapoor', 'vikram.kapoor@example.com', 'vikram.kapoor@example.com', '+91-9000001013', '$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu', 'Manager', 'EMPLOYEE', 'Operations', 'Operations Director', 'Full-time', '2018-06-18', 'Chandigarh', 'Active'),
    ('10000000-0000-4000-8000-000000001014', 'EMP-1014', 'Aditi', 'Joshi', 'aditi.joshi@example.com', 'aditi.joshi@example.com', '+91-9000001014', '$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu', 'Employee', 'EMPLOYEE', 'Engineering', 'Junior Software Engineer', 'PROBATION', '2026-10-01', 'Bengaluru', 'Active'),
    ('10000000-0000-4000-8000-000000001015', 'EMP-1015', 'Karan', 'Bedi', 'karan.bedi@example.com', 'karan.bedi@example.com', '+91-9000001015', '$2a$10$dNRQTlvKhJDZUVjDuOF1IO3ZiJfPxSwLLf6nFMRRPdQLKSLr2jmpu', 'Employee', 'EMPLOYEE', 'Finance', 'Finance Analyst', 'PROBATION', '2026-11-02', 'Chandigarh', 'Active')
ON CONFLICT (id) DO NOTHING;

UPDATE employees SET manager_id = '10000000-0000-4000-8000-000000001012' WHERE id = '10000000-0000-4000-8000-000000001001' AND manager_id IS NULL;
UPDATE employees SET manager_id = '10000000-0000-4000-8000-000000001006' WHERE id IN (
    '10000000-0000-4000-8000-000000001002',
    '10000000-0000-4000-8000-000000001003',
    '10000000-0000-4000-8000-000000001004',
    '10000000-0000-4000-8000-000000001005',
    '10000000-0000-4000-8000-000000001007',
    '10000000-0000-4000-8000-000000001008',
    '10000000-0000-4000-8000-000000001009',
    '10000000-0000-4000-8000-000000001010',
    '10000000-0000-4000-8000-000000001014',
    '10000000-0000-4000-8000-000000001015'
) AND manager_id IS NULL;
UPDATE employees SET manager_id = '10000000-0000-4000-8000-000000001011' WHERE id = '10000000-0000-4000-8000-000000001006' AND manager_id IS NULL;
UPDATE employees SET manager_id = '10000000-0000-4000-8000-000000001013' WHERE id = '10000000-0000-4000-8000-000000001011' AND manager_id IS NULL;
UPDATE employees SET manager_id = '10000000-0000-4000-8000-000000001012' WHERE id = '10000000-0000-4000-8000-000000001013' AND manager_id IS NULL;

INSERT INTO leave_holidays (holiday_date, name) VALUES
    ('2026-10-20', 'Dussehra'),
    ('2026-11-08', 'Diwali'),
    ('2026-11-24', 'Guru Nanak Jayanti'),
    ('2026-12-25', 'Christmas Day'),
    ('2027-01-26', 'Republic Day')
ON CONFLICT (holiday_date) DO NOTHING;

INSERT INTO leave_balances (employee_id, leave_type_id, year, allocated, carry_forward, used, pending)
SELECT e.id, lt.id, y.yr, lt.annual_allowance, 0, 0, 0
FROM employees e
CROSS JOIN leave_types lt
CROSS JOIN (SELECT DISTINCT unnest(ARRAY[2026, EXTRACT(YEAR FROM NOW())::int]) AS yr) y
WHERE lt.active = true
ON CONFLICT (employee_id, leave_type_id, year) DO NOTHING;

INSERT INTO asset_inventory (id, asset_code, asset_type, asset_name) VALUES
    ('20000000-0000-4000-8000-000000000101', 'AST-LAP-101', 'Laptop', 'MacBook Air M3'),
    ('20000000-0000-4000-8000-000000000102', 'AST-LAP-102', 'Laptop', 'MacBook Pro 14 M3'),
    ('20000000-0000-4000-8000-000000000103', 'AST-MON-103', 'Monitor', 'Dell 24 FHD IPS Monitor'),
    ('20000000-0000-4000-8000-000000000111', 'AST-LAP-111', 'Laptop', 'ThinkPad X1 Carbon')
ON CONFLICT (id) DO NOTHING;

INSERT INTO asset_assignments (id, employee_id, asset_id, assigned_on, acknowledgement_status, condition_at_assignment, is_active) VALUES
    ('30000000-0000-4000-8000-000000000101', '10000000-0000-4000-8000-000000001001', '20000000-0000-4000-8000-000000000101', '2026-11-01T09:00:00Z', 'PENDING', 'New', true),
    ('30000000-0000-4000-8000-000000000102', '10000000-0000-4000-8000-000000001002', '20000000-0000-4000-8000-000000000102', '2026-11-02T09:00:00Z', 'PENDING', 'New', true),
    ('30000000-0000-4000-8000-000000000103', '10000000-0000-4000-8000-000000001003', '20000000-0000-4000-8000-000000000103', '2026-11-03T09:00:00Z', 'PENDING', 'Good', true)
ON CONFLICT (id) DO NOTHING;
