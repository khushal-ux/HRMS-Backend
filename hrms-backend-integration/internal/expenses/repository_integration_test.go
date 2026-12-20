package expenses

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wil/hrms/migrations"
)

type expenseDBFixture struct {
	repo                           *Repository
	pool                           *pgxpool.Pool
	employee1, employee2, category string
}

func newExpenseDBFixture(t *testing.T) expenseDBFixture {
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
		t.Fatalf("generate test schema: %v", err)
	}
	schema := "expense_test_" + hex.EncodeToString(salt[:])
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
	fixture := expenseDBFixture{repo: NewRepository(pool), pool: pool, employee1: uuid.NewString(), employee2: uuid.NewString()}
	for _, employeeID := range []string{fixture.employee1, fixture.employee2} {
		if _, err := pool.Exec(ctx, `INSERT INTO employees(id) VALUES($1)`, employeeID); err != nil {
			t.Fatalf("insert employee: %v", err)
		}
	}
	if err := pool.QueryRow(ctx, `SELECT id::text FROM expense_categories WHERE name='Other'`).Scan(&fixture.category); err != nil {
		t.Fatalf("load expense category: %v", err)
	}
	return fixture
}

func (f expenseDBFixture) createDraft(t *testing.T, employeeID, title string) string {
	t.Helper()
	id := uuid.NewString()
	_, err := f.pool.Exec(context.Background(), `INSERT INTO expense_items(id,employee_id,category_id,title,expense_date,currency,amount_original,exchange_rate) VALUES($1,$2,$3,$4,$5,'USD',10,1)`, id, employeeID, f.category, title, time.Now().Format("2006-01-02"))
	if err != nil {
		t.Fatalf("insert draft expense: %v", err)
	}
	return id
}

func parseExpenseIDs(t *testing.T, ids ...string) []uuid.UUID {
	t.Helper()
	result := make([]uuid.UUID, len(ids))
	for i, id := range ids {
		parsed, err := uuid.Parse(id)
		if err != nil {
			t.Fatal(err)
		}
		result[i] = parsed
	}
	return result
}

func TestSubmitClaimIntegrationAndListing(t *testing.T) {
	f := newExpenseDBFixture(t)
	first := f.createDraft(t, f.employee1, "Taxi")
	second := f.createDraft(t, f.employee1, "Hotel")
	claim, err := f.repo.SubmitClaim(context.Background(), f.employee1, parseExpenseIDs(t, first, second))
	if err != nil {
		t.Fatalf("submit claim: %v", err)
	}
	if claim.ID == "" || claim.Status != "SUBMITTED" || claim.SubmittedAt == "" {
		t.Fatalf("unexpected claim: %+v", claim)
	}
	var submitted int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM expense_items WHERE claim_id=$1 AND status='SUBMITTED'`, claim.ID).Scan(&submitted); err != nil || submitted != 2 {
		t.Fatalf("submitted expense count=%d err=%v", submitted, err)
	}
	items, total, err := f.repo.ListClaims(context.Background(), f.employee1, 1, 20)
	if err != nil || total != 1 || len(items) != 1 || items[0].EmployeeID != f.employee1 {
		t.Fatalf("claim listing=%+v total=%d err=%v", items, total, err)
	}
	other, otherTotal, err := f.repo.ListClaims(context.Background(), f.employee2, 1, 20)
	if err != nil || otherTotal != 0 || len(other) != 0 {
		t.Fatalf("employee saw another employee's claim: %+v total=%d err=%v", other, otherTotal, err)
	}
}

func TestSubmitClaimRejectsOwnershipStatusAndMissingIDs(t *testing.T) {
	f := newExpenseDBFixture(t)
	foreign := f.createDraft(t, f.employee2, "Foreign")
	if _, err := f.repo.SubmitClaim(context.Background(), f.employee1, parseExpenseIDs(t, foreign)); err != ErrExpenseNotFound {
		t.Fatalf("foreign expense error=%v", err)
	}
	submitted := f.createDraft(t, f.employee1, "Already submitted")
	if _, err := f.pool.Exec(context.Background(), `UPDATE expense_items SET status='SUBMITTED' WHERE id=$1`, submitted); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.SubmitClaim(context.Background(), f.employee1, parseExpenseIDs(t, submitted)); err != ErrNotDraft {
		t.Fatalf("submitted expense error=%v", err)
	}
	if _, err := f.repo.SubmitClaim(context.Background(), f.employee1, parseExpenseIDs(t, uuid.NewString())); err != ErrExpenseNotFound {
		t.Fatalf("missing expense error=%v", err)
	}
	var claims int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM expense_claims`).Scan(&claims); err != nil || claims != 0 {
		t.Fatalf("invalid request created claims=%d err=%v", claims, err)
	}
}

func TestSubmitClaimRollsBackOnClaimInsertAndItemUpdateFailures(t *testing.T) {
	for _, failAt := range []string{"claim", "item"} {
		t.Run(failAt, func(t *testing.T) {
			f := newExpenseDBFixture(t)
			expenseID := f.createDraft(t, f.employee1, "Rollback")
			if failAt == "claim" {
				_, err := f.pool.Exec(context.Background(), `CREATE FUNCTION fail_claim_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected claim insert failure'; END $$`)
				if err != nil {
					t.Fatal(err)
				}
				_, err = f.pool.Exec(context.Background(), `CREATE TRIGGER fail_claim_insert BEFORE INSERT ON expense_claims FOR EACH ROW EXECUTE FUNCTION fail_claim_insert()`)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				_, err := f.pool.Exec(context.Background(), `CREATE FUNCTION fail_item_submit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.status='SUBMITTED' THEN RAISE EXCEPTION 'injected item update failure'; END IF; RETURN NEW; END $$`)
				if err != nil {
					t.Fatal(err)
				}
				_, err = f.pool.Exec(context.Background(), `CREATE TRIGGER fail_item_submit BEFORE UPDATE ON expense_items FOR EACH ROW EXECUTE FUNCTION fail_item_submit()`)
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err := f.repo.SubmitClaim(context.Background(), f.employee1, parseExpenseIDs(t, expenseID)); err == nil {
				t.Fatal("expected injected database failure")
			}
			var claimCount int
			if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM expense_claims`).Scan(&claimCount); err != nil || claimCount != 0 {
				t.Fatalf("claim rollback count=%d err=%v", claimCount, err)
			}
			var status string
			if err := f.pool.QueryRow(context.Background(), `SELECT status::text FROM expense_items WHERE id=$1`, expenseID).Scan(&status); err != nil || status != "DRAFT" {
				t.Fatalf("expense rollback status=%q err=%v", status, err)
			}
		})
	}
}

func TestConcurrentExpenseClaimsSubmitAnExpenseOnce(t *testing.T) {
	f := newExpenseDBFixture(t)
	expenseID := f.createDraft(t, f.employee1, "Concurrent")
	ids := parseExpenseIDs(t, expenseID)
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() { <-start; _, err := f.repo.SubmitClaim(context.Background(), f.employee1, ids); results <- err }()
	}
	close(start)
	first, second := <-results, <-results
	if !((first == nil && second == ErrNotDraft) || (second == nil && first == ErrNotDraft)) {
		t.Fatalf("expected one success and one conflict, got %v and %v", first, second)
	}
	var count int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM expense_claims`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("claims created=%d err=%v", count, err)
	}
}

func TestClaimPaginationIntegration(t *testing.T) {
	f := newExpenseDBFixture(t)
	for i := 0; i < 3; i++ {
		expenseID := f.createDraft(t, f.employee1, "Page")
		if _, err := f.repo.SubmitClaim(context.Background(), f.employee1, parseExpenseIDs(t, expenseID)); err != nil {
			t.Fatal(err)
		}
	}
	first, total, err := f.repo.ListClaims(context.Background(), f.employee1, 1, 2)
	if err != nil || total != 3 || len(first) != 2 {
		t.Fatalf("first page len=%d total=%d err=%v", len(first), total, err)
	}
	second, secondTotal, err := f.repo.ListClaims(context.Background(), f.employee1, 2, 2)
	if err != nil || secondTotal != 3 || len(second) != 1 {
		t.Fatalf("second page len=%d total=%d err=%v", len(second), secondTotal, err)
	}
	empty, emptyTotal, err := f.repo.ListClaims(context.Background(), f.employee2, 1, 20)
	if err != nil || emptyTotal != 0 || len(empty) != 0 {
		t.Fatalf("empty page=%v total=%d err=%v", empty, emptyTotal, err)
	}
}

func TestExpenseCreateStoresUploadedReceiptURL(t *testing.T) {
	f := newExpenseDBFixture(t)
	receiptURL := "https://storage.example/receipts/receipt-key"
	id, err := f.repo.Create(context.Background(), f.employee1, CreateExpenseRequest{
		CategoryID: f.category, Title: "Expense with receipt", ExpenseDate: time.Now().Format("2006-01-02"),
		Currency: "USD", AmountOriginal: 25, ExchangeRate: 1, ReceiptURL: receiptURL,
	})
	if err != nil {
		t.Fatalf("create expense: %v", err)
	}
	var storedURL string
	if err := f.pool.QueryRow(context.Background(), `SELECT receipt_url FROM expense_items WHERE id=$1`, id).Scan(&storedURL); err != nil || storedURL != receiptURL {
		t.Fatalf("stored receipt URL=%q err=%v", storedURL, err)
	}
}
