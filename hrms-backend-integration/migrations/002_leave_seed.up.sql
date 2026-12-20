INSERT INTO leave_types (code,name,description,annual_allowance,carry_forward,max_carry_forward,requires_document,min_notice_days,max_consecutive_days,paid) VALUES
('EL','Earned Leave','Accrued annual leave',15,TRUE,30,FALSE,7,15,TRUE),
('CL','Casual Leave','Short personal leave',7,FALSE,0,FALSE,1,3,TRUE),
('SL','Sick Leave','Leave for illness',7,FALSE,0,TRUE,0,30,TRUE),
('MARRIAGE','Marriage Leave','Leave for employee marriage',5,FALSE,0,TRUE,14,5,TRUE),
('MATERNITY','Maternity Leave','Maternity leave',182,FALSE,0,TRUE,30,182,TRUE),
('PATERNITY','Paternity Leave','Paternity leave',15,FALSE,0,TRUE,7,15,TRUE),
('BEREAVEMENT','Bereavement Leave','Leave following death of a close relative',5,FALSE,0,TRUE,0,5,TRUE),
('NATIONAL_HOLIDAY','National Holiday','National holiday leave',0,FALSE,0,FALSE,0,1,TRUE),
('FLOATER','Floater Leave','Floating holiday leave',2,FALSE,0,FALSE,3,2,TRUE),
('LOP','Loss of Pay','Unpaid leave',0,FALSE,0,FALSE,0,30,FALSE);
