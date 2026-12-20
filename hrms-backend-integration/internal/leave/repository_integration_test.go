package leave

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wil/hrms/migrations"
)

func integrationRepository(t *testing.T) (*Repository, *pgxpool.Pool, string, string, string) {
	t.Helper()
	url := os.Getenv("HRMS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set HRMS_TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("connect test database: %v", err)
	}
	var salt [8]byte
	if _, err := rand.Read(salt[:]); err != nil {
		admin.Close()
		t.Fatalf("generate test schema name: %v", err)
	}
	schema := "leave_test_" + hex.EncodeToString(salt[:])
	if _, err := admin.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		admin.Close()
		t.Fatalf("create test schema: %v", err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(context.Background(), `DROP SCHEMA `+schema+` CASCADE`); admin.Close() })
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("parse test database config: %v", err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatalf("create isolated test pool: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := migrations.Apply(ctx, pool); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	const employeeID = "10000000-0000-4000-8000-000000000001"
	if _, err := pool.Exec(ctx, `INSERT INTO employees(id,employment_type) VALUES($1,'REGULAR')`, employeeID); err != nil {
		t.Fatalf("insert test employee: %v", err)
	}
	var leaveTypeID string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM leave_types WHERE code='CL'`).Scan(&leaveTypeID); err != nil {
		t.Fatalf("load seeded casual leave: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO leave_balances(employee_id,leave_type_id,year,allocated) VALUES($1,$2,$3,10)`, employeeID, leaveTypeID, time.Now().Year()); err != nil {
		t.Fatalf("insert test balance: %v", err)
	}
	return NewRepository(pool), pool, employeeID, leaveTypeID, schema
}

func TestRepositoryApplyLeaveIntegration(t *testing.T) {
	repo, pool, employeeID, leaveTypeID, _ := integrationRepository(t)
	today := time.Now().Format("2006-01-02")
	result, err := repo.ApplyLeave(context.Background(), employeeID, ApplyLeaveRequest{LeaveTypeID: leaveTypeID, FromDate: today, ToDate: today}, 1)
	if err != nil {
		t.Fatalf("apply leave: %v", err)
	}
	if result.ID == "" || result.Status != "PENDING" {
		t.Fatalf("unexpected leave response: %+v", result)
	}
	var count int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM leave_requests WHERE employee_id=$1`, employeeID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected one leave request, count=%d err=%v", count, err)
	}
	var pending float64
	if err := pool.QueryRow(context.Background(), `SELECT pending FROM leave_balances WHERE employee_id=$1 AND leave_type_id=$2`, employeeID, leaveTypeID).Scan(&pending); err != nil || pending != 1 {
		t.Fatalf("expected pending balance 1, got %v err=%v", pending, err)
	}
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM leave_policy_log WHERE changed_by=$1 AND action='DEDUCTION'`, employeeID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected one deduction audit, count=%d err=%v", count, err)
	}
}

func TestYearEnd(t *testing.T) {
	repo, pool, employeeID, clID, _ := integrationRepository(t)
	ctx := context.Background()
	var elID, slID string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM leave_types WHERE code='EL'`).Scan(&elID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT id::text FROM leave_types WHERE code='SL'`).Scan(&slID); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		id        string
		allocated float64
	}{{elID, 30}, {slID, 12}} {
		if _, err := pool.Exec(ctx, `INSERT INTO leave_balances(employee_id,leave_type_id,year,allocated) VALUES($1,$2,$3,$4)`, employeeID, row.id, time.Now().Year(), row.allocated); err != nil {
			t.Fatal(err)
		}
	}
	count, err := repo.YearEndReset(ctx)
	if err != nil {
		t.Fatalf("reset: %v", err)
	}
	if count != 3 {
		t.Fatalf("expected 3 reset rows, got %d", count)
	}
	for _, row := range []struct {
		id   string
		want float64
	}{{clID, 0}, {slID, 0}, {elID, 20}} {
		var got float64
		if err := pool.QueryRow(ctx, `SELECT allocated+carry_forward-used-pending FROM leave_balances WHERE employee_id=$1 AND leave_type_id=$2 AND year=$3`, employeeID, row.id, time.Now().Year()).Scan(&got); err != nil || got != row.want {
			t.Fatalf("type %s balance=%v want=%v err=%v", row.id, got, row.want, err)
		}
	}
	var events int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM leave_policy_log WHERE changed_by=$1 AND event_type='YEAR_END_RESET'`, employeeID).Scan(&events); err != nil || events != 3 {
		t.Fatalf("expected three reset events, got %d err=%v", events, err)
	}
}

func TestQuarterlyAccrual(t *testing.T) {
	repo, pool, employeeID, clID, _ := integrationRepository(t)
	ctx := context.Background()
	var elID string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM leave_types WHERE code='EL'`).Scan(&elID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{clID, elID} {
		if _, err := pool.Exec(ctx, `UPDATE leave_types SET is_quarterly=true,quarterly_quota=2 WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
		if id == elID {
			if _, err := pool.Exec(ctx, `INSERT INTO leave_balances(employee_id,leave_type_id,year,allocated) VALUES($1,$2,$3,0)`, employeeID, id, time.Now().Year()); err != nil {
				t.Fatal(err)
			}
		}
	}
	count, err := repo.AccrueQuarterly(ctx, employeeID)
	if err != nil {
		t.Fatalf("accrue: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected two accruals, got %d", count)
	}
	for _, id := range []string{clID, elID} {
		var got float64
		if err := pool.QueryRow(ctx, `SELECT allocated FROM leave_balances WHERE employee_id=$1 AND leave_type_id=$2 AND year=$3`, employeeID, id, time.Now().Year()).Scan(&got); err != nil || got != 12 {
			t.Fatalf("allocated=%v want 12 err=%v", got, err)
		}
	}
	count, err = repo.AccrueQuarterly(ctx, employeeID)
	if err != nil || count != 0 {
		t.Fatalf("accrual should be idempotent: count=%d err=%v", count, err)
	}
}

func TestRepositoryRollsBackWhenAuditInsertFails(t *testing.T) {
	repo, pool, employeeID, leaveTypeID, _ := integrationRepository(t)
	_, err := pool.Exec(context.Background(), `CREATE FUNCTION reject_leave_deduction() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected audit failure'; END $$`)
	if err != nil {
		t.Fatalf("create injected failure function: %v", err)
	}
	_, err = pool.Exec(context.Background(), `CREATE TRIGGER reject_leave_deduction BEFORE INSERT ON leave_policy_log FOR EACH ROW EXECUTE FUNCTION reject_leave_deduction()`)
	if err != nil {
		t.Fatalf("create injected failure trigger: %v", err)
	}
	today := time.Now().Format("2006-01-02")
	_, err = repo.ApplyLeave(context.Background(), employeeID, ApplyLeaveRequest{LeaveTypeID: leaveTypeID, FromDate: today, ToDate: today}, 1)
	if err == nil || errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("expected audit failure, got %v", err)
	}
	var requests int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM leave_requests WHERE employee_id=$1`, employeeID).Scan(&requests); err != nil || requests != 0 {
		t.Fatalf("leave request was not rolled back: count=%d err=%v", requests, err)
	}
	var pending float64
	if err := pool.QueryRow(context.Background(), `SELECT pending FROM leave_balances WHERE employee_id=$1 AND leave_type_id=$2`, employeeID, leaveTypeID).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("balance deduction was not rolled back: pending=%v err=%v", pending, err)
	}
}

func createPendingRequest(t *testing.T, repo *Repository, employeeID, leaveTypeID string) string {
	t.Helper()
	today := time.Now().Format("2006-01-02")
	result, err := repo.ApplyLeave(context.Background(), employeeID, ApplyLeaveRequest{LeaveTypeID: leaveTypeID, FromDate: today, ToDate: today}, 1.5)
	if err != nil {
		t.Fatalf("create pending fixture: %v", err)
	}
	return result.ID
}

func TestBalanceRestoreOnCancellation(t *testing.T) {
	repo, pool, employeeID, leaveTypeID, _ := integrationRepository(t)
	requestID := createPendingRequest(t, repo, employeeID, leaveTypeID)
	if err := repo.CancelLeave(context.Background(), requestID, employeeID); err != nil {
		t.Fatalf("cancel request: %v", err)
	}
	var status string
	if err := pool.QueryRow(context.Background(), `SELECT status::text FROM leave_requests WHERE id=$1`, requestID).Scan(&status); err != nil || status != "CANCELLED" {
		t.Fatalf("request status=%q err=%v", status, err)
	}
	var pending float64
	if err := pool.QueryRow(context.Background(), `SELECT pending FROM leave_balances WHERE employee_id=$1 AND leave_type_id=$2`, employeeID, leaveTypeID).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("pending balance=%v err=%v", pending, err)
	}
	var eventType string
	var changeDays float64
	if err := pool.QueryRow(context.Background(), `SELECT event_type,change_days FROM leave_policy_log WHERE changed_by=$1 AND event_type='CANCELLATION'`, employeeID).Scan(&eventType, &changeDays); err != nil || eventType != "CANCELLATION" || changeDays != 1.5 {
		t.Fatalf("cancellation log event=%q days=%v err=%v", eventType, changeDays, err)
	}
}

func TestBalanceDeductionOnApproval(t *testing.T) {
	repo, pool, employeeID, leaveTypeID, _ := integrationRepository(t)
	ctx := context.Background()
	today := time.Now().Format("2006-01-02")
	request, err := repo.ApplyLeave(ctx, employeeID, ApplyLeaveRequest{LeaveTypeID: leaveTypeID, FromDate: today, ToDate: today}, 1)
	if err != nil {
		t.Fatal(err)
	}
	decideIntegration(t, pool, request.ID, employeeID, "rm", "approve")
	var pending, used float64
	if err := pool.QueryRow(ctx, `SELECT pending,used FROM leave_balances WHERE employee_id=$1 AND leave_type_id=$2`, employeeID, leaveTypeID).Scan(&pending, &used); err != nil || pending != 0 || used != 1 {
		t.Fatalf("pending=%v used=%v err=%v", pending, used, err)
	}
}

func TestBalanceRestoreOnRejection(t *testing.T) {
	repo, pool, employeeID, leaveTypeID, _ := integrationRepository(t)
	ctx := context.Background()
	today := time.Now().Format("2006-01-02")
	request, err := repo.ApplyLeave(ctx, employeeID, ApplyLeaveRequest{LeaveTypeID: leaveTypeID, FromDate: today, ToDate: today}, 1)
	if err != nil {
		t.Fatal(err)
	}
	decideIntegration(t, pool, request.ID, employeeID, "rm", "reject")
	var pending float64
	if err := pool.QueryRow(ctx, `SELECT pending FROM leave_balances WHERE employee_id=$1 AND leave_type_id=$2`, employeeID, leaveTypeID).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("pending=%v err=%v", pending, err)
	}
	var logs int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM leave_policy_log WHERE changed_by=$1 AND event_type='CANCELLATION'`, employeeID).Scan(&logs); err != nil || logs != 1 {
		t.Fatalf("rejection audit count=%d err=%v", logs, err)
	}
}

func TestEL5dDualApproval(t *testing.T) {
	repo, pool, employeeID, _, _ := integrationRepository(t)
	ctx := context.Background()
	var elID string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM leave_types WHERE code='EL'`).Scan(&elID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO leave_balances(employee_id,leave_type_id,year,allocated) VALUES($1,$2,$3,10)`, employeeID, elID, time.Now().Year()); err != nil {
		t.Fatal(err)
	}
	today := time.Now().Format("2006-01-02")
	request, err := repo.ApplyLeave(ctx, employeeID, ApplyLeaveRequest{LeaveTypeID: elID, FromDate: today, ToDate: today}, 6)
	if err != nil {
		t.Fatal(err)
	}
	decideIntegration(t, pool, request.ID, employeeID, "rm", "approve")
	var status, hr string
	if err := pool.QueryRow(ctx, `SELECT status::text,hr_status FROM leave_requests WHERE id=$1`, request.ID).Scan(&status, &hr); err != nil || status != "PENDING" || hr != "PENDING" {
		t.Fatalf("after RM approval status=%s hr=%s err=%v", status, hr, err)
	}
	decideIntegration(t, pool, request.ID, employeeID, "hr", "approve")
	if err := pool.QueryRow(ctx, `SELECT status::text FROM leave_requests WHERE id=$1`, request.ID).Scan(&status); err != nil || status != "APPROVED" {
		t.Fatalf("after HR approval status=%s err=%v", status, err)
	}
}

func decideIntegration(t *testing.T, pool *pgxpool.Pool, id, actor, level, decision string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	h := NewHandler(NewService(NewRepository(pool)))
	router := gin.New()
	router.POST("/approvals/leaves/:level/:id/:decision", func(c *gin.Context) { c.Set("claims", Claims{EmployeeID: actor}); h.DecideApproval(pool)(c) })
	req := httptest.NewRequest(http.MethodPost, "/approvals/leaves/"+level+"/"+id+"/"+decision, nil)
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("decision returned %d: %s", res.Code, res.Body.String())
	}
}

func TestRepositoryCancelRollsBackWhenBalanceRestoreFails(t *testing.T) {
	repo, pool, employeeID, leaveTypeID, _ := integrationRepository(t)
	requestID := createPendingRequest(t, repo, employeeID, leaveTypeID)
	_, err := pool.Exec(context.Background(), `CREATE FUNCTION reject_balance_restore() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.pending < OLD.pending THEN RAISE EXCEPTION 'injected balance failure'; END IF; RETURN NEW; END $$`)
	if err != nil {
		t.Fatalf("create injected failure function: %v", err)
	}
	_, err = pool.Exec(context.Background(), `CREATE TRIGGER reject_balance_restore BEFORE UPDATE ON leave_balances FOR EACH ROW EXECUTE FUNCTION reject_balance_restore()`)
	if err != nil {
		t.Fatalf("create injected failure trigger: %v", err)
	}
	if err := repo.CancelLeave(context.Background(), requestID, employeeID); err == nil {
		t.Fatal("expected balance restoration failure")
	}
	assertCancellationRolledBack(t, pool, requestID, employeeID, leaveTypeID, 1.5)
}

func TestRepositoryCancelRollsBackWhenCancellationLogFails(t *testing.T) {
	repo, pool, employeeID, leaveTypeID, _ := integrationRepository(t)
	requestID := createPendingRequest(t, repo, employeeID, leaveTypeID)
	_, err := pool.Exec(context.Background(), `CREATE FUNCTION reject_cancellation_log() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.event_type='CANCELLATION' THEN RAISE EXCEPTION 'injected log failure'; END IF; RETURN NEW; END $$`)
	if err != nil {
		t.Fatalf("create injected failure function: %v", err)
	}
	_, err = pool.Exec(context.Background(), `CREATE TRIGGER reject_cancellation_log BEFORE INSERT ON leave_policy_log FOR EACH ROW EXECUTE FUNCTION reject_cancellation_log()`)
	if err != nil {
		t.Fatalf("create injected failure trigger: %v", err)
	}
	if err := repo.CancelLeave(context.Background(), requestID, employeeID); err == nil {
		t.Fatal("expected cancellation log failure")
	}
	assertCancellationRolledBack(t, pool, requestID, employeeID, leaveTypeID, 1.5)
}

func assertCancellationRolledBack(t *testing.T, pool *pgxpool.Pool, requestID, employeeID, leaveTypeID string, expectedPending float64) {
	t.Helper()
	var status string
	if err := pool.QueryRow(context.Background(), `SELECT status::text FROM leave_requests WHERE id=$1`, requestID).Scan(&status); err != nil || status != "PENDING" {
		t.Fatalf("request status after rollback=%q err=%v", status, err)
	}
	var pending float64
	if err := pool.QueryRow(context.Background(), `SELECT pending FROM leave_balances WHERE employee_id=$1 AND leave_type_id=$2`, employeeID, leaveTypeID).Scan(&pending); err != nil || pending != expectedPending {
		t.Fatalf("pending after rollback=%v err=%v", pending, err)
	}
}

func TestRepositoryConcurrentCancelRestoresBalanceOnce(t *testing.T) {
	repo, pool, employeeID, leaveTypeID, _ := integrationRepository(t)
	requestID := createPendingRequest(t, repo, employeeID, leaveTypeID)
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() { <-start; results <- repo.CancelLeave(context.Background(), requestID, employeeID) }()
	}
	close(start)
	first, second := <-results, <-results
	if !((first == nil && errors.Is(second, ErrLeaveNotPending)) || (second == nil && errors.Is(first, ErrLeaveNotPending))) {
		t.Fatalf("expected one success and one conflict, got %v and %v", first, second)
	}
	var pending float64
	if err := pool.QueryRow(context.Background(), `SELECT pending FROM leave_balances WHERE employee_id=$1 AND leave_type_id=$2`, employeeID, leaveTypeID).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("pending after concurrent cancellation=%v err=%v", pending, err)
	}
}
