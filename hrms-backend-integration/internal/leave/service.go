// Package leave contains the service layer for leave management.
package leave

import (
	"context"
	"errors"
	"time"
)

var ErrInvalidDateRange = errors.New("invalid leave date range")
var ErrInvalidHalfDay = errors.New("invalid half-day selection")
var ErrAdvanceNotice = errors.New("advance notice required")
var ErrProbationLeaveRestricted = errors.New("probation employees may apply for sick leave only")
var ErrHalfDayNotAllowed = errors.New("half-day leave is allowed for casual leave only")

type Service struct {
	repo    LeaveRepo
	now     func() time.Time
	ownerFn func(context.Context, string) (string, string, error)
}

func NewService(repo LeaveRepo) *Service {
	return &Service{repo: repo, now: time.Now, ownerFn: repo.Owner}
}

// NewServiceWithClock allows deterministic tests of date-based leave rules.
func NewServiceWithClock(repo LeaveRepo, now func() time.Time) *Service {
	return &Service{repo: repo, now: now, ownerFn: repo.Owner}
}
func (s *Service) GetAllTypes(ctx context.Context) ([]LeaveType, error) {
	return s.repo.GetAllTypes(ctx)
}
func (s *Service) GetBalances(ctx context.Context, employeeID string) ([]BalanceDTO, error) {
	return s.repo.GetBalances(ctx, employeeID)
}
func (s *Service) GetHistory(ctx context.Context, employeeID string, page, limit int, leaveType, status string) ([]LeaveRequestDTO, int, error) {
	return s.repo.GetHistory(ctx, employeeID, page, limit, leaveType, status)
}
func (s *Service) GetPending(ctx context.Context, employeeID, requestedEmployeeID string) ([]LeaveRequestDTO, error) {
	if employeeID != requestedEmployeeID {
		return nil, ErrOwnership
	}
	return s.repo.GetPending(ctx, employeeID)
}

type leaveAnalyticsRepo interface {
	GetStats(context.Context, string) (LeaveStatsDTO, error)
	GetPolicyLog(context.Context, string, string) ([]PolicyLogDTO, error)
	AccrueQuarterly(context.Context, string) (int, error)
}

func (s *Service) analyticsRepo() (leaveAnalyticsRepo, error) {
	r, ok := s.repo.(leaveAnalyticsRepo)
	if !ok {
		return nil, errors.New("leave analytics are unavailable")
	}
	return r, nil
}
func (s *Service) GetStats(ctx context.Context, employeeID string) (LeaveStatsDTO, error) {
	r, err := s.analyticsRepo()
	if err != nil {
		return LeaveStatsDTO{}, err
	}
	return r.GetStats(ctx, employeeID)
}
func (s *Service) GetPolicyLog(ctx context.Context, employeeID, code string) ([]PolicyLogDTO, error) {
	r, err := s.analyticsRepo()
	if err != nil {
		return nil, err
	}
	return r.GetPolicyLog(ctx, employeeID, code)
}
func (s *Service) AccrueQuarterly(ctx context.Context, actor string) (int, error) {
	r, err := s.analyticsRepo()
	if err != nil {
		return 0, err
	}
	return r.AccrueQuarterly(ctx, actor)
}
func (s *Service) YearEndReset(ctx context.Context) (int, error) {
	r, err := s.analyticsRepo()
	if err != nil {
		return 0, err
	}
	repo, ok := r.(interface {
		YearEndReset(context.Context) (int, error)
	})
	if !ok {
		return 0, errors.New("year-end reset is unavailable")
	}
	return repo.YearEndReset(ctx)
}

func (s *Service) Cancel(ctx context.Context, leaveRequestID, employeeID string) error {
	ownerID, status, err := s.ownerFn(ctx, leaveRequestID)
	if errors.Is(err, ErrLeaveNotFound) {
		return ErrLeaveNotFound
	}
	if err != nil {
		return err
	}
	if ownerID != employeeID {
		// Do not reveal that another employee's leave request exists.
		return ErrLeaveNotFound
	}
	if status != "PENDING" {
		return ErrLeaveNotPending
	}
	return s.repo.CancelLeave(ctx, leaveRequestID, employeeID)
}

func (s *Service) Apply(ctx context.Context, employeeID string, req ApplyLeaveRequest) (AppliedLeaveDTO, error) {
	from, err := time.Parse("2006-01-02", req.FromDate)
	if err != nil {
		return AppliedLeaveDTO{}, ErrInvalidDateRange
	}
	to, err := time.Parse("2006-01-02", req.ToDate)
	if err != nil || to.Before(from) {
		return AppliedLeaveDTO{}, ErrInvalidDateRange
	}
	typ, err := s.repo.GetLeaveType(ctx, req.LeaveTypeID)
	if err != nil {
		return AppliedLeaveDTO{}, err
	}
	employee, err := s.repo.GetEmployeeLeaveDetails(ctx, employeeID)
	if err != nil {
		return AppliedLeaveDTO{}, err
	}
	if employee.EmploymentType == "PROBATION" && typ.Code != "SL" {
		return AppliedLeaveDTO{}, ErrProbationLeaveRestricted
	}
	if req.IsHalfDay {
		if typ.Code != "CL" {
			return AppliedLeaveDTO{}, ErrHalfDayNotAllowed
		}
		if req.HalfDaySession != "FIRST_HALF" && req.HalfDaySession != "SECOND_HALF" {
			return AppliedLeaveDTO{}, ErrInvalidHalfDay
		}
		if from != to {
			return AppliedLeaveDTO{}, ErrInvalidHalfDay
		}
	} else if req.HalfDaySession != "" {
		return AppliedLeaveDTO{}, ErrInvalidHalfDay
	}
	if err := s.validateAdvanceNotice(ctx, typ.Code, from); err != nil {
		return AppliedLeaveDTO{}, err
	}
	holidays, err := s.repo.GetHolidays(ctx, from, to)
	if err != nil {
		return AppliedLeaveDTO{}, err
	}
	rawDays := WorkingDays(from, to, holidays)
	days := ApplySandwichPolicy(from, to, holidays)
	if req.IsHalfDay && rawDays > 0 {
		days = 0.5
	}
	if req.IsHalfDay && rawDays == 0 {
		return AppliedLeaveDTO{}, ErrInvalidDateRange
	}
	if days <= 0 {
		return AppliedLeaveDTO{}, ErrInvalidDateRange
	}
	return s.repo.ApplyLeave(ctx, employeeID, req, days)
}

func (s *Service) validateAdvanceNotice(ctx context.Context, leaveCode string, from time.Time) error {
	todayValue := s.now().In(time.Local)
	today := time.Date(todayValue.Year(), todayValue.Month(), todayValue.Day(), 0, 0, 0, 0, time.UTC)
	requested := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	switch leaveCode {
	case "EL":
		if WorkingDays(today, requested, nil) < 5 {
			return ErrAdvanceNotice
		}
	case "CL":
		if requested.After(today.AddDate(0, 0, 1)) {
			return ErrAdvanceNotice
		}
	case "SL":
		end := today.AddDate(0, 0, 366)
		holidayDates, err := s.repo.GetHolidays(ctx, today, end)
		if err != nil {
			return err
		}
		nextWorking := today.AddDate(0, 0, 1)
		for nextWorking.Before(end) && WorkingDays(nextWorking, nextWorking, holidayDates) == 0 {
			nextWorking = nextWorking.AddDate(0, 0, 1)
		}
		if requested.After(nextWorking) {
			return ErrAdvanceNotice
		}
	}
	return nil
}

// WorkingDays counts weekdays in the inclusive date range, excluding holidays.
func WorkingDays(from, to time.Time, holidays []time.Time) float64 {
	holidaySet := make(map[string]struct{}, len(holidays))
	for _, date := range holidays {
		holidaySet[date.Format("2006-01-02")] = struct{}{}
	}
	var total float64
	for day := from; !day.After(to); day = day.AddDate(0, 0, 1) {
		if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
			continue
		}
		if _, ok := holidaySet[day.Format("2006-01-02")]; !ok {
			total++
		}
	}
	return total
}

// ApplySandwichPolicy counts every calendar day within a leave interval that
// contains at least one working leave day, including intervening weekends and holidays.
func ApplySandwichPolicy(from, to time.Time, holidays []time.Time) float64 {
	if WorkingDays(from, to, holidays) == 0 {
		return 0
	}
	return float64(int(to.Sub(from).Hours()/24) + 1)
}
