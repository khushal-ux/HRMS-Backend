// Package leave contains the repository layer for leave management.
package leave

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wil/hrms/internal/notifications"
	"golang.org/x/sync/errgroup"
)

var ErrInsufficientBalance = errors.New("insufficient leave balance")
var ErrInvalidLeaveType = errors.New("invalid leave type")
var ErrLeaveNotFound = errors.New("leave request not found")
var ErrLeaveNotPending = errors.New("leave request is not pending")

const EventYearEndComplete = "EventYearEndComplete"

func DispatchYearEndComplete(ctx context.Context, db *pgxpool.Pool) error {
	rows, err := db.Query(ctx, `SELECT id::text FROM employees WHERE status='Active'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	dispatcher := notifications.NewService(db)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if err := dispatcher.Dispatch(ctx, EventYearEndComplete, id); err != nil {
			return err
		}
	}
	return rows.Err()
}

type LeaveType struct {
	ID                 string  `db:"id" json:"id"`
	Code               string  `db:"code" json:"code"`
	Name               string  `db:"name" json:"name"`
	Description        string  `db:"description" json:"description"`
	AnnualAllowance    float64 `db:"annual_allowance" json:"annual_allowance"`
	CarryForward       bool    `db:"carry_forward" json:"carry_forward"`
	MaxCarryForward    float64 `db:"max_carry_forward" json:"max_carry_forward"`
	RequiresDocument   bool    `db:"requires_document" json:"requires_document"`
	MinNoticeDays      int     `db:"min_notice_days" json:"min_notice_days"`
	MaxConsecutiveDays int     `db:"max_consecutive_days" json:"max_consecutive_days"`
	Paid               bool    `db:"paid" json:"paid"`
	Active             bool    `db:"active" json:"active"`
}

type BalanceDTO struct {
	LeaveTypeID string  `db:"leave_type_id" json:"leave_type_id"`
	Code        string  `db:"code" json:"code"`
	Name        string  `db:"name" json:"name"`
	Year        int     `db:"year" json:"year"`
	Allocated   float64 `db:"allocated" json:"allocated"`
	Used        float64 `db:"used" json:"used"`
	Pending     float64 `db:"pending" json:"pending"`
	Available   float64 `db:"available" json:"available"`
}

type LeaveRequestDTO struct {
	ID            string  `db:"id" json:"id"`
	EmployeeID    string  `db:"employee_id" json:"employee_id"`
	LeaveTypeID   string  `db:"leave_type_id" json:"leave_type_id"`
	LeaveTypeCode string  `db:"leave_type_code" json:"leave_type_code"`
	LeaveTypeName string  `db:"leave_type_name" json:"leave_type_name"`
	FromDate      string  `db:"from_date" json:"from_date"`
	ToDate        string  `db:"to_date" json:"to_date"`
	Days          float64 `db:"days" json:"days"`
	Status        string  `db:"status" json:"status"`
	Reason        string  `db:"reason" json:"reason"`
	CreatedAt     string  `db:"created_at" json:"created_at"`
}

type PieSeries struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
}
type WeeklyBar struct {
	Day  int     `json:"day"`
	Days float64 `json:"days"`
}
type MonthlyBar struct {
	Month int     `json:"month"`
	Days  float64 `json:"days"`
}
type LeaveStatsDTO struct {
	PieData       []PieSeries  `json:"pieData"`
	WeeklyPattern []WeeklyBar  `json:"weeklyPattern"`
	MonthlyBars   []MonthlyBar `json:"monthlyBars"`
}
type PolicyLogDTO struct {
	EventDate    string  `json:"eventDate"`
	ChangeDay    float64 `json:"changeDay"`
	BalanceAfter float64 `json:"balanceAfter"`
	EventType    string  `json:"eventType"`
}

type ApplyLeaveRequest struct {
	LeaveTypeID    string   `json:"leave_type_id" binding:"required,uuid" validate:"required,uuid"`
	FromDate       string   `json:"from_date" binding:"required" validate:"required,datetime=2006-01-02"`
	ToDate         string   `json:"to_date" binding:"required" validate:"required,datetime=2006-01-02,gtfield=FromDate"`
	IsHalfDay      bool     `json:"is_half_day"`
	HalfDaySession string   `json:"half_day_session" validate:"omitempty,oneof=FIRST_HALF SECOND_HALF"`
	Note           string   `json:"note"`
	NotifyIDs      []string `json:"notify_ids" binding:"dive,uuid"`
}

type AppliedLeaveDTO struct {
	ID             string  `json:"id"`
	LeaveTypeID    string  `json:"leave_type_id"`
	FromDate       string  `json:"from_date"`
	ToDate         string  `json:"to_date"`
	TotalDays      float64 `json:"total_days"`
	IsHalfDay      bool    `json:"is_half_day"`
	HalfDaySession string  `json:"half_day_session,omitempty"`
	Note           string  `json:"note"`
	Status         string  `json:"status"`
}

type EmployeeLeaveDetails struct {
	EmploymentType string
}

type LeaveRepo interface {
	GetAllTypes(context.Context) ([]LeaveType, error)
	GetBalances(context.Context, string) ([]BalanceDTO, error)
	GetHistory(context.Context, string, int, int, string, string) ([]LeaveRequestDTO, int, error)
	GetPending(context.Context, string) ([]LeaveRequestDTO, error)
	GetLeaveType(context.Context, string) (LeaveType, error)
	GetEmployeeLeaveDetails(context.Context, string) (EmployeeLeaveDetails, error)
	GetHolidays(context.Context, time.Time, time.Time) ([]time.Time, error)
	ApplyLeave(context.Context, string, ApplyLeaveRequest, float64) (AppliedLeaveDTO, error)
	Owner(context.Context, string) (string, string, error)
	CancelLeave(context.Context, string, string) error
}

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

func (r *Repository) GetLeaveType(ctx context.Context, id string) (LeaveType, error) {
	var typ LeaveType
	err := r.db.QueryRow(ctx, `SELECT id, code, name, description, annual_allowance, carry_forward, max_carry_forward, requires_document, min_notice_days, max_consecutive_days, paid, active FROM leave_types WHERE id=$1 AND active=true`, id).Scan(&typ.ID, &typ.Code, &typ.Name, &typ.Description, &typ.AnnualAllowance, &typ.CarryForward, &typ.MaxCarryForward, &typ.RequiresDocument, &typ.MinNoticeDays, &typ.MaxConsecutiveDays, &typ.Paid, &typ.Active)
	if errors.Is(err, pgx.ErrNoRows) {
		return LeaveType{}, ErrInvalidLeaveType
	}
	if err != nil {
		return LeaveType{}, fmt.Errorf("load leave type: %w", err)
	}
	return typ, nil
}

func (r *Repository) GetEmployeeLeaveDetails(ctx context.Context, employeeID string) (EmployeeLeaveDetails, error) {
	var details EmployeeLeaveDetails
	err := r.db.QueryRow(ctx, `SELECT employment_type FROM employees WHERE id=$1`, employeeID).Scan(&details.EmploymentType)
	if errors.Is(err, pgx.ErrNoRows) {
		return EmployeeLeaveDetails{}, fmt.Errorf("employee not found")
	}
	if err != nil {
		return EmployeeLeaveDetails{}, fmt.Errorf("load employee leave details: %w", err)
	}
	return details, nil
}

func (r *Repository) GetHolidays(ctx context.Context, from, to time.Time) ([]time.Time, error) {
	rows, err := r.db.Query(ctx, `SELECT holiday_date FROM leave_holidays WHERE holiday_date BETWEEN $1 AND $2`, from, to)
	if err != nil {
		return nil, fmt.Errorf("query leave holidays: %w", err)
	}
	defer rows.Close()
	var dates []time.Time
	for rows.Next() {
		var date time.Time
		if err := rows.Scan(&date); err != nil {
			return nil, fmt.Errorf("scan leave holiday: %w", err)
		}
		dates = append(dates, date)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate leave holidays: %w", err)
	}
	return dates, nil
}

func (r *Repository) ApplyLeave(ctx context.Context, employeeID string, req ApplyLeaveRequest, totalDays float64) (AppliedLeaveDTO, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return AppliedLeaveDTO{}, fmt.Errorf("begin leave application: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var available float64
	year, _ := time.Parse("2006-01-02", req.FromDate)
	err = tx.QueryRow(ctx, `SELECT allocated + carry_forward - used - pending FROM leave_balances WHERE employee_id=$1 AND leave_type_id=$2 AND year=$3 FOR UPDATE`, employeeID, req.LeaveTypeID, year.Year()).Scan(&available)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && available < totalDays) {
		return AppliedLeaveDTO{}, ErrInsufficientBalance
	}
	if err != nil {
		return AppliedLeaveDTO{}, fmt.Errorf("read leave balance: %w", err)
	}
	var result AppliedLeaveDTO
	err = tx.QueryRow(ctx, `INSERT INTO leave_requests(employee_id,leave_type_id,from_date,to_date,days,is_half_day,half_day_session,reason,status,notify_ids) VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,'')::half_day_session,$8,'PENDING',$9) RETURNING id::text,leave_type_id::text,from_date::text,to_date::text,days,is_half_day,COALESCE(half_day_session::text,''),reason,status::text`, employeeID, req.LeaveTypeID, req.FromDate, req.ToDate, totalDays, req.IsHalfDay, req.HalfDaySession, req.Note, req.NotifyIDs).Scan(&result.ID, &result.LeaveTypeID, &result.FromDate, &result.ToDate, &result.TotalDays, &result.IsHalfDay, &result.HalfDaySession, &result.Note, &result.Status)
	if err != nil {
		return AppliedLeaveDTO{}, fmt.Errorf("insert leave request: %w", err)
	}
	tag, err := tx.Exec(ctx, `UPDATE leave_balances SET pending=pending+$1, updated_at=NOW() WHERE employee_id=$2 AND leave_type_id=$3 AND year=$4`, totalDays, employeeID, req.LeaveTypeID, year.Year())
	if err != nil {
		return AppliedLeaveDTO{}, fmt.Errorf("deduct leave balance: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return AppliedLeaveDTO{}, ErrInsufficientBalance
	}
	if _, err := tx.Exec(ctx, `INSERT INTO leave_policy_log(leave_type_id,leave_type_code,changed_by,action) VALUES($1,(SELECT code FROM leave_types WHERE id=$1),$2,'DEDUCTION')`, req.LeaveTypeID, employeeID); err != nil {
		return AppliedLeaveDTO{}, fmt.Errorf("insert leave policy log: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return AppliedLeaveDTO{}, fmt.Errorf("commit leave application: %w", err)
	}
	return result, nil
}

func (r *Repository) Owner(ctx context.Context, id string) (string, string, error) {
	var employeeID, status string
	err := r.db.QueryRow(ctx, `SELECT employee_id::text,status::text FROM leave_requests WHERE id=$1`, id).Scan(&employeeID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrLeaveNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("load leave request owner: %w", err)
	}
	return employeeID, status, nil
}

func (r *Repository) CancelLeave(ctx context.Context, id, employeeID string) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin leave cancellation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var ownerID, leaveTypeID, status string
	var totalDays float64
	var year int
	err = tx.QueryRow(ctx, `SELECT employee_id::text,leave_type_id::text,days,status::text,EXTRACT(YEAR FROM from_date)::int FROM leave_requests WHERE id=$1 FOR UPDATE`, id).Scan(&ownerID, &leaveTypeID, &totalDays, &status, &year)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrLeaveNotFound
	}
	if err != nil {
		return fmt.Errorf("lock leave request for cancellation: %w", err)
	}
	if ownerID != employeeID {
		return ErrLeaveNotFound
	}
	if status != "PENDING" {
		return ErrLeaveNotPending
	}

	tag, err := tx.Exec(ctx, `UPDATE leave_requests SET status='CANCELLED',updated_at=NOW() WHERE id=$1 AND employee_id=$2 AND status='PENDING'`, id, employeeID)
	if err != nil {
		return fmt.Errorf("cancel leave request: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaveNotPending
	}
	tag, err = tx.Exec(ctx, `UPDATE leave_balances SET pending=pending-$1,updated_at=NOW() WHERE employee_id=$2 AND leave_type_id=$3 AND year=$4 AND pending >= $1`, totalDays, employeeID, leaveTypeID, year)
	if err != nil {
		return fmt.Errorf("restore leave balance: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("restore leave balance: matching pending balance not found")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO leave_policy_log(leave_type_id,leave_type_code,changed_by,action,event_type,change_days) SELECT $1,code,$2,'CANCELLATION','CANCELLATION',$3 FROM leave_types WHERE id=$1`, leaveTypeID, employeeID, totalDays); err != nil {
		return fmt.Errorf("insert cancellation policy log: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit leave cancellation: %w", err)
	}
	return nil
}

func (r *Repository) GetAllTypes(ctx context.Context) ([]LeaveType, error) {
	rows, err := r.db.Query(ctx, `SELECT id, code, name, description, annual_allowance, carry_forward, max_carry_forward, requires_document, min_notice_days, max_consecutive_days, paid, active FROM leave_types WHERE active=true ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("query leave types: %w", err)
	}
	defer rows.Close()
	types, err := pgx.CollectRows(rows, pgx.RowToStructByName[LeaveType])
	if err != nil {
		return nil, fmt.Errorf("collect leave types: %w", err)
	}
	return types, nil
}

func (r *Repository) GetBalances(ctx context.Context, employeeID string) ([]BalanceDTO, error) {
	rows, err := r.db.Query(ctx, `SELECT b.leave_type_id, t.code, t.name, b.year, b.allocated, b.used, b.pending, b.allocated + b.carry_forward - b.used - b.pending AS available FROM leave_balances b JOIN leave_types t ON t.id=b.leave_type_id WHERE b.employee_id=$1 AND b.year=EXTRACT(YEAR FROM NOW())::int ORDER BY t.name`, employeeID)
	if err != nil {
		return nil, fmt.Errorf("query leave balances: %w", err)
	}
	defer rows.Close()
	items, err := pgx.CollectRows(rows, pgx.RowToStructByName[BalanceDTO])
	if err != nil {
		return nil, fmt.Errorf("collect leave balances: %w", err)
	}
	return items, nil
}

func (r *Repository) GetHistory(ctx context.Context, employeeID string, page, limit int, leaveType, status string) ([]LeaveRequestDTO, int, error) {
	where := []string{"lr.employee_id=$1"}
	args := []any{employeeID}
	if leaveType != "" {
		args = append(args, leaveType)
		where = append(where, fmt.Sprintf("(lt.code=$%d OR lt.id::text=$%d)", len(args), len(args)))
	}
	if status != "" {
		args = append(args, strings.ToUpper(status))
		where = append(where, fmt.Sprintf("lr.status=$%d", len(args)))
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := r.db.QueryRow(ctx, `SELECT count(*) FROM leave_requests lr JOIN leave_types lt ON lt.id=lr.leave_type_id WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count leave history: %w", err)
	}
	args = append(args, limit, (page-1)*limit)
	rows, err := r.db.Query(ctx, `SELECT lr.id,lr.employee_id,lr.leave_type_id,lt.code AS leave_type_code,lt.name AS leave_type_name,lr.from_date::text,lr.to_date::text,lr.days,lr.status::text,lr.reason,lr.created_at::text FROM leave_requests lr JOIN leave_types lt ON lt.id=lr.leave_type_id WHERE `+clause+fmt.Sprintf(" ORDER BY lr.created_at DESC LIMIT $%d OFFSET $%d", len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("query leave history: %w", err)
	}
	defer rows.Close()
	items, err := pgx.CollectRows(rows, pgx.RowToStructByName[LeaveRequestDTO])
	if err != nil {
		return nil, 0, fmt.Errorf("collect leave history: %w", err)
	}
	return items, total, nil
}

func (r *Repository) GetPending(ctx context.Context, employeeID string) ([]LeaveRequestDTO, error) {
	rows, err := r.db.Query(ctx, `SELECT lr.id,lr.employee_id,lr.leave_type_id,lt.code AS leave_type_code,lt.name AS leave_type_name,lr.from_date::text,lr.to_date::text,lr.days,lr.status::text,lr.reason,lr.created_at::text FROM leave_requests lr JOIN leave_types lt ON lt.id=lr.leave_type_id WHERE lr.employee_id=$1 AND lr.status='PENDING' ORDER BY lr.created_at DESC`, employeeID)
	if err != nil {
		return nil, fmt.Errorf("query pending leave: %w", err)
	}
	defer rows.Close()
	items, err := pgx.CollectRows(rows, pgx.RowToStructByName[LeaveRequestDTO])
	if err != nil {
		return nil, fmt.Errorf("collect pending leave: %w", err)
	}
	return items, nil
}

func (r *Repository) GetStats(ctx context.Context, employeeID string) (LeaveStatsDTO, error) {
	stats := LeaveStatsDTO{PieData: []PieSeries{}, WeeklyPattern: []WeeklyBar{}, MonthlyBars: []MonthlyBar{}}
	yearStart := time.Date(time.Now().Year(), 1, 1, 0, 0, 0, 0, time.Local)
	g, ctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		rows, err := r.db.Query(ctx, `SELECT lt.name,SUM(lr.days) FROM leave_requests lr JOIN leave_types lt ON lt.id=lr.leave_type_id WHERE lr.employee_id=$1 AND lr.status='APPROVED' AND lr.created_at >= $2 GROUP BY lt.name ORDER BY lt.name`, employeeID, yearStart)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item PieSeries
			if err := rows.Scan(&item.Name, &item.Value); err != nil {
				return err
			}
			stats.PieData = append(stats.PieData, item)
		}
		return rows.Err()
	})
	g.Go(func() error {
		rows, err := r.db.Query(ctx, `SELECT EXTRACT(DOW FROM from_date)::int,SUM(days) FROM leave_requests WHERE employee_id=$1 AND status='APPROVED' AND created_at >= $2 GROUP BY 1 ORDER BY 1`, employeeID, yearStart)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item WeeklyBar
			if err := rows.Scan(&item.Day, &item.Days); err != nil {
				return err
			}
			stats.WeeklyPattern = append(stats.WeeklyPattern, item)
		}
		return rows.Err()
	})
	g.Go(func() error {
		rows, err := r.db.Query(ctx, `SELECT EXTRACT(MONTH FROM from_date)::int,SUM(days) FROM leave_requests WHERE employee_id=$1 AND status='APPROVED' AND created_at >= $2 GROUP BY 1 ORDER BY 1`, employeeID, yearStart)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item MonthlyBar
			if err := rows.Scan(&item.Month, &item.Days); err != nil {
				return err
			}
			stats.MonthlyBars = append(stats.MonthlyBars, item)
		}
		return rows.Err()
	})
	if err := g.Wait(); err != nil {
		return LeaveStatsDTO{}, fmt.Errorf("query leave statistics: %w", err)
	}
	return stats, nil
}

func (r *Repository) GetPolicyLog(ctx context.Context, employeeID, code string) ([]PolicyLogDTO, error) {
	rows, err := r.db.Query(ctx, `SELECT to_char(lpl.changed_at,'YYYY-MM-DD'),COALESCE(lpl.change_days,0),COALESCE(lpl.balance_after,0),COALESCE(lpl.event_type,lpl.action) FROM leave_policy_log lpl JOIN leave_types lt ON lt.id=lpl.leave_type_id WHERE lpl.changed_by=$1 AND lt.code=$2 ORDER BY lpl.changed_at ASC`, employeeID, code)
	if err != nil {
		return nil, fmt.Errorf("query leave policy history: %w", err)
	}
	defer rows.Close()
	items := make([]PolicyLogDTO, 0)
	for rows.Next() {
		var item PolicyLogDTO
		if err := rows.Scan(&item.EventDate, &item.ChangeDay, &item.BalanceAfter, &item.EventType); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *Repository) AccrueQuarterly(ctx context.Context, actor string) (int, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var started int
	if err := tx.QueryRow(ctx, `INSERT INTO leave_accrual_runs(year,quarter) VALUES(EXTRACT(YEAR FROM NOW())::int,EXTRACT(QUARTER FROM NOW())::int) ON CONFLICT DO NOTHING RETURNING 1`).Scan(&started); errors.Is(err, pgx.ErrNoRows) {
		if err := tx.Commit(ctx); err != nil {
			return 0, err
		}
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	rows, err := tx.Query(ctx, `SELECT e.id::text,t.id::text,t.quarterly_quota FROM employees e CROSS JOIN leave_types t WHERE e.status='Active' AND t.is_quarterly=true ORDER BY e.id,t.id`)
	if err != nil {
		return 0, err
	}
	type accrual struct {
		employee, typ string
		quota         float64
	}
	list := []accrual{}
	for rows.Next() {
		var a accrual
		if err := rows.Scan(&a.employee, &a.typ, &a.quota); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, a)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	for _, a := range list {
		if _, err := tx.Exec(ctx, `INSERT INTO leave_balances(employee_id,leave_type_id,year,allocated) VALUES($2,$3,EXTRACT(YEAR FROM NOW())::int,$1) ON CONFLICT(employee_id,leave_type_id,year) DO UPDATE SET allocated=leave_balances.allocated+EXCLUDED.allocated,updated_at=NOW()`, a.quota, a.employee, a.typ); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO leave_policy_log(leave_type_id,leave_type_code,changed_by,action,event_type,change_days,balance_after) SELECT $1,code,$2,'ACCRUAL','ACCRUAL',$3,(SELECT allocated+carry_forward-used-pending FROM leave_balances WHERE employee_id=$4 AND leave_type_id=$1 AND year=EXTRACT(YEAR FROM NOW())::int) FROM leave_types WHERE id=$1`, a.typ, actor, a.quota, a.employee); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return len(list), nil
}

// YearEndReset closes current-year leave balances and writes an audit row per balance.
func (r *Repository) YearEndReset(ctx context.Context) (int, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin year-end leave reset: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `SELECT b.employee_id::text,b.leave_type_id::text,t.code,b.allocated,b.carry_forward,b.used,b.pending FROM leave_balances b JOIN leave_types t ON t.id=b.leave_type_id WHERE b.year=EXTRACT(YEAR FROM NOW())::int FOR UPDATE OF b`)
	if err != nil {
		return 0, err
	}
	type balanceRow struct {
		employee, typ, code             string
		allocated, carry, used, pending float64
	}
	balances := []balanceRow{}
	for rows.Next() {
		var b balanceRow
		if err := rows.Scan(&b.employee, &b.typ, &b.code, &b.allocated, &b.carry, &b.used, &b.pending); err != nil {
			rows.Close()
			return 0, err
		}
		balances = append(balances, b)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	affected := 0
	for _, b := range balances {
		var allocated, carry, used, pending float64
		switch b.code {
		case "CL", "SL":
			allocated, carry, used, pending = 0, 0, 0, 0
		case "EL":
			allocated, carry, used, pending = b.allocated, b.carry, b.used, b.pending
			available := allocated + carry - used - pending
			if available < 0 {
				allocated, carry, used, pending = 0, 0, 0, 0
			} else if available > 20 {
				allocated -= available - 20
			}
			if allocated < 0 {
				allocated = 0
			}
			if carry < 0 {
				carry = 0
			}
			if used < 0 {
				used = 0
			}
			if pending < 0 {
				pending = 0
			}
		default:
			continue
		}
		balanceAfter := allocated + carry - used - pending
		if _, err := tx.Exec(ctx, `UPDATE leave_balances SET allocated=$1,carry_forward=$2,used=$3,pending=$4,updated_at=NOW() WHERE employee_id=$5 AND leave_type_id=$6 AND year=EXTRACT(YEAR FROM NOW())::int`, allocated, carry, used, pending, b.employee, b.typ); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO leave_policy_log(leave_type_id,leave_type_code,changed_by,action,event_type,change_days,balance_after) VALUES($1,$2,$3,'YEAR_END_RESET','YEAR_END_RESET',$4,$5)`, b.typ, b.code, b.employee, balanceAfter-(b.allocated+b.carry-b.used-b.pending), balanceAfter); err != nil {
			return 0, err
		}
		affected++
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit year-end leave reset: %w", err)
	}
	return affected, nil
}
