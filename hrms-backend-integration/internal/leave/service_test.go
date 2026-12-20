package leave

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

type leaveRepoStub struct {
	typErr, holidayErr, applyErr error
	ownerErr, cancelErr          error
	typ                          LeaveType
	employee                     EmployeeLeaveDetails
	holidayDates                 []time.Time
	days                         float64
	applied                      int
	ownerID, ownerStatus         string
	cancelled                    int
}

func (r *leaveRepoStub) GetAllTypes(context.Context) ([]LeaveType, error)          { return nil, nil }
func (r *leaveRepoStub) GetBalances(context.Context, string) ([]BalanceDTO, error) { return nil, nil }
func (r *leaveRepoStub) GetHistory(context.Context, string, int, int, string, string) ([]LeaveRequestDTO, int, error) {
	return nil, 0, nil
}
func (r *leaveRepoStub) GetPending(context.Context, string) ([]LeaveRequestDTO, error) {
	return nil, nil
}
func (r *leaveRepoStub) GetLeaveType(context.Context, string) (LeaveType, error) {
	return r.typ, r.typErr
}
func (r *leaveRepoStub) GetEmployeeLeaveDetails(context.Context, string) (EmployeeLeaveDetails, error) {
	return r.employee, nil
}
func (r *leaveRepoStub) GetHolidays(context.Context, time.Time, time.Time) ([]time.Time, error) {
	return r.holidayDates, r.holidayErr
}
func (r *leaveRepoStub) ApplyLeave(_ context.Context, _ string, _ ApplyLeaveRequest, days float64) (AppliedLeaveDTO, error) {
	r.applied++
	r.days = days
	return AppliedLeaveDTO{ID: "created"}, r.applyErr
}
func (r *leaveRepoStub) Owner(context.Context, string) (string, string, error) {
	return r.ownerID, r.ownerStatus, r.ownerErr
}
func (r *leaveRepoStub) CancelLeave(context.Context, string, string) error {
	r.cancelled++
	return r.cancelErr
}

func TestSandwichPolicy(t *testing.T) {
	repo := &leaveRepoStub{typ: LeaveType{Code: "OTHER"}}
	svc := NewService(repo)
	_, err := svc.Apply(context.Background(), "employee", ApplyLeaveRequest{LeaveTypeID: "type", FromDate: "2026-12-04", ToDate: "2026-12-07"})
	if err != nil {
		t.Fatal(err)
	}
	if repo.days != 4 {
		t.Fatalf("expected sandwich total 4, got %v", repo.days)
	}
}

func TestAdvanceNoticeEL(t *testing.T) {
	repo := &leaveRepoStub{typ: LeaveType{Code: "EL"}}
	_, err := NewServiceWithClock(repo, func() time.Time { return time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC) }).Apply(context.Background(), "employee", ApplyLeaveRequest{LeaveTypeID: "type", FromDate: "2026-12-10", ToDate: "2026-12-10"})
	if !errors.Is(err, ErrAdvanceNotice) {
		t.Fatalf("expected 422-mapped advance notice error for three working days, got %v", err)
	}
}

func TestApplyRejectsInvalidDateRange(t *testing.T) {
	svc := NewService(&leaveRepoStub{})
	_, err := svc.Apply(context.Background(), "employee", ApplyLeaveRequest{LeaveTypeID: "type", FromDate: "2026-12-08", ToDate: "2026-12-07"})
	if !errors.Is(err, ErrInvalidDateRange) {
		t.Fatalf("expected invalid date range, got %v", err)
	}
}

func TestApplyPropagatesInvalidTypeAndInsufficientBalance(t *testing.T) {
	for _, test := range []struct {
		name string
		stub *leaveRepoStub
		want error
	}{
		{"invalid type", &leaveRepoStub{typErr: ErrInvalidLeaveType}, ErrInvalidLeaveType},
		{"insufficient balance", &leaveRepoStub{typ: LeaveType{Code: "OTHER"}, applyErr: ErrInsufficientBalance}, ErrInsufficientBalance},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := testService(test.stub).Apply(context.Background(), "employee", ApplyLeaveRequest{LeaveTypeID: "type", FromDate: "2026-12-07", ToDate: "2026-12-07"})
			if !errors.Is(err, test.want) {
				t.Fatalf("expected %v, got %v", test.want, err)
			}
		})
	}
}

func testService(repo *leaveRepoStub) *Service {
	return NewServiceWithClock(repo, func() time.Time { return time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC) })
}

func TestAdvanceNoticeRules(t *testing.T) {
	cases := []struct {
		name, code, from string
		holidays         []time.Time
		wantErr          error
	}{
		{"EL five working days", "EL", "2026-12-11", nil, nil},
		{"EL less than five working days", "EL", "2026-12-10", nil, ErrAdvanceNotice},
		{"CL today", "CL", "2026-12-07", nil, nil},
		{"CL tomorrow", "CL", "2026-12-08", nil, nil},
		{"CL after tomorrow", "CL", "2026-12-09", nil, ErrAdvanceNotice},
		{"SL next working day", "SL", "2026-12-08", nil, nil},
		{"SL later than next working day", "SL", "2026-12-09", nil, ErrAdvanceNotice},
		{"SL skips holiday", "SL", "2026-12-09", []time.Time{time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)}, nil},
		{"SL beyond holiday-adjusted next day", "SL", "2026-12-10", []time.Time{time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)}, ErrAdvanceNotice},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &leaveRepoStub{typ: LeaveType{Code: tc.code}, holidayDates: tc.holidays}
			_, err := testService(repo).Apply(context.Background(), "employee", ApplyLeaveRequest{LeaveTypeID: "type", FromDate: tc.from, ToDate: tc.from})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("want error %v, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestProbationLeaveRestriction(t *testing.T) {
	for _, code := range []string{"SL", "EL", "CL"} {
		t.Run(code, func(t *testing.T) {
			repo := &leaveRepoStub{typ: LeaveType{Code: code}, employee: EmployeeLeaveDetails{EmploymentType: "PROBATION"}}
			_, err := testService(repo).Apply(context.Background(), "employee", ApplyLeaveRequest{LeaveTypeID: "type", FromDate: "2026-12-07", ToDate: "2026-12-07"})
			if code == "SL" && err != nil {
				t.Fatalf("probation sick leave should be allowed: %v", err)
			}
			if code != "SL" && !errors.Is(err, ErrProbationLeaveRestricted) {
				t.Fatalf("expected probation restriction, got %v", err)
			}
		})
	}
}

func TestProbationRestrictionReturns403(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &leaveRepoStub{typ: LeaveType{Code: "CL"}, employee: EmployeeLeaveDetails{EmploymentType: "PROBATION"}}
	h := NewHandler(testService(repo))
	router := gin.New()
	router.POST("/leave/apply", func(c *gin.Context) { c.Set("claims", Claims{EmployeeID: "employee"}); h.Apply(c) })
	req := httptest.NewRequest(http.MethodPost, "/leave/apply", strings.NewReader(`{"leave_type_id":"00000000-0000-4000-8000-000000000001","from_date":"2026-12-07","to_date":"2026-12-07"}`))
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, req)
	if resp.Code != http.StatusForbidden {
		t.Fatalf("want HTTP 403, got %d: %s", resp.Code, resp.Body.String())
	}
}

func TestHalfDayRules(t *testing.T) {
	for _, tc := range []struct {
		name, code, session string
		want                error
	}{
		{"CL first half", "CL", "FIRST_HALF", nil},
		{"CL second half", "CL", "SECOND_HALF", nil},
		{"CL no session", "CL", "", ErrInvalidHalfDay},
		{"EL half day", "EL", "FIRST_HALF", ErrHalfDayNotAllowed},
		{"SL half day", "SL", "SECOND_HALF", ErrHalfDayNotAllowed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &leaveRepoStub{typ: LeaveType{Code: tc.code}}
			_, err := testService(repo).Apply(context.Background(), "employee", ApplyLeaveRequest{LeaveTypeID: "type", FromDate: "2026-12-07", ToDate: "2026-12-07", IsHalfDay: true, HalfDaySession: tc.session})
			if !errors.Is(err, tc.want) {
				t.Fatalf("want error %v, got %v", tc.want, err)
			}
			if tc.want != nil && repo.applied != 0 {
				t.Fatal("invalid half-day reached repository")
			}
		})
	}
}

func TestCancelOwnershipAndStatusGuard(t *testing.T) {
	cases := []struct {
		name, owner, status string
		ownerErr, want      error
	}{
		{"own pending request", "employee", "PENDING", nil, nil},
		{"other employee request is hidden", "someone-else", "PENDING", nil, ErrLeaveNotFound},
		{"missing request", "", "", ErrLeaveNotFound, ErrLeaveNotFound},
		{"approved request", "employee", "APPROVED", nil, ErrLeaveNotPending},
		{"rejected request", "employee", "REJECTED", nil, ErrLeaveNotPending},
		{"cancelled request", "employee", "CANCELLED", nil, ErrLeaveNotPending},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &leaveRepoStub{ownerID: tc.owner, ownerStatus: tc.status, ownerErr: tc.ownerErr}
			err := NewService(repo).Cancel(context.Background(), "request-id", "employee")
			if !errors.Is(err, tc.want) {
				t.Fatalf("want error %v, got %v", tc.want, err)
			}
			wantCalls := 0
			if tc.want == nil {
				wantCalls = 1
			}
			if repo.cancelled != wantCalls {
				t.Fatalf("cancel repository called %d times, want %d", repo.cancelled, wantCalls)
			}
		})
	}
}

func TestWorkingDaysExcludesWeekendsAndHolidays(t *testing.T) {
	from, _ := time.Parse("2006-01-02", "2026-12-07")
	to, _ := time.Parse("2006-01-02", "2026-12-11")
	holiday, _ := time.Parse("2006-01-02", "2026-12-09")
	if got := WorkingDays(from, to, []time.Time{holiday}); got != 4 {
		t.Fatalf("expected 4 working days, got %v", got)
	}
}
