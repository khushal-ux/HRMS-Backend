package expenses

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type storageStub struct {
	url string
	err error
	key string
}

func (s *storageStub) Upload(_ context.Context, _ multipart.File, key string) (string, error) {
	s.key = key
	return s.url, s.err
}

func runUploadHandler(body []byte, contentType string, authenticated bool, storage StorageService) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	service := NewService(nil, nil, storage)
	handler := NewHandler(service)
	request := httptest.NewRequest(http.MethodPost, "/expenses/receipts/upload", bytes.NewReader(body))
	request.Header.Set("Content-Type", contentType)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = request
	if authenticated {
		ctx.Set("claims", Claims{EmployeeID: "10000000-0000-4000-8000-000000000001"})
	}
	handler.UploadReceipt(ctx)
	return recorder
}

func multipartReceipt(t *testing.T, includeFile, includeCategory bool, size int) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if includeCategory {
		if err := writer.WriteField("doc_category", "TRAVEL"); err != nil {
			t.Fatal(err)
		}
	}
	if includeFile {
		part, err := writer.CreateFormFile("file", "../../untrusted receipt.pdf")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(bytes.Repeat([]byte("x"), size)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes(), writer.FormDataContentType()
}

func TestUploadReceiptSuccessUsesStorageURLAndSafeKey(t *testing.T) {
	body, contentType := multipartReceipt(t, true, true, 32)
	storage := &storageStub{url: "https://bucket.s3.region.amazonaws.com/actual"}
	recorder := runUploadHandler(body, contentType, true, storage)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), storage.url) {
		t.Fatalf("response omitted storage URL: %s", recorder.Body.String())
	}
	if !strings.HasPrefix(storage.key, "receipts/10000000-0000-4000-8000-000000000001/TRAVEL/") || strings.Contains(storage.key, "untrusted") {
		t.Fatalf("unexpected storage key %q", storage.key)
	}
}

func TestUploadReceiptValidationAndFailures(t *testing.T) {
	validBody, validType := multipartReceipt(t, true, true, 1)
	missingFile, missingFileType := multipartReceipt(t, false, true, 0)
	missingCategory, missingCategoryType := multipartReceipt(t, true, false, 1)
	largeBody, largeType := multipartReceipt(t, true, true, maxReceiptRequestBytes+1)
	storageFailure := &storageStub{err: errors.New("storage failed")}
	cases := []struct {
		name        string
		body        []byte
		contentType string
		auth        bool
		storage     StorageService
		wantStatus  int
	}{
		{"missing claims", validBody, validType, false, &storageStub{}, http.StatusUnauthorized},
		{"missing file", missingFile, missingFileType, true, &storageStub{}, http.StatusBadRequest},
		{"missing category", missingCategory, missingCategoryType, true, &storageStub{}, http.StatusBadRequest},
		{"over 10 MiB", largeBody, largeType, true, &storageStub{}, http.StatusRequestEntityTooLarge},
		{"invalid multipart", []byte("not multipart"), "text/plain", true, &storageStub{}, http.StatusBadRequest},
		{"storage failure", validBody, validType, true, storageFailure, http.StatusBadGateway},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := runUploadHandler(tc.body, tc.contentType, tc.auth, tc.storage).Code; got != tc.wantStatus {
				t.Fatalf("status=%d, want %d", got, tc.wantStatus)
			}
		})
	}
}

func TestClaimPaginationRejectsInvalidValuesBeforeRepository(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := NewService(nil, nil)
	handler := NewHandler(service)
	for _, query := range []string{"?page=0", "?page=nope", "?limit=101", "?limit=0"} {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/expenses/claims"+query, nil)
		ctx.Set("claims", Claims{EmployeeID: "10000000-0000-4000-8000-000000000001"})
		handler.GetClaims(ctx)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("query %s status=%d, want 400", query, recorder.Code)
		}
	}
}

func TestSubmitClaimRejectsEmptyAndDuplicateIDs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := NewHandler(NewService(nil, nil))
	id := "10000000-0000-4000-8000-000000000001"
	for _, payload := range []string{`{"expense_ids":[]}`, `{"expense_ids":["` + id + `","` + id + `"]}`} {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodPost, "/expenses/claims", strings.NewReader(payload))
		ctx.Request.Header.Set("Content-Type", "application/json")
		ctx.Set("claims", Claims{EmployeeID: "20000000-0000-4000-8000-000000000001"})
		handler.SubmitClaim(ctx)
		if recorder.Code != http.StatusBadRequest {
			t.Errorf("payload %s status=%d, want 400", payload, recorder.Code)
		}
	}
}

func expenseTestRouter(f expenseDBFixture) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if id := c.GetHeader("X-Employee-ID"); id != "" {
			c.Set("claims", Claims{EmployeeID: id})
		}
		c.Next()
	})
	repo := NewRepository(f.pool)
	h := NewHandler(NewService(repo, repo.Owner))
	h.RegisterRoutes(router)
	h.RegisterExtraRoutes(router, f.pool)
	return router
}

func expenseRequest(t *testing.T, router http.Handler, method, path, actor, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if actor != "" {
		req.Header.Set("X-Employee-ID", actor)
	}
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	return res
}

func TestFullClaimLifecycle(t *testing.T) {
	f := newExpenseDBFixture(t)
	ctx := context.Background()
	rmID, financeID := uuid.NewString(), uuid.NewString()
	for _, row := range []struct{ id, role string }{{rmID, "Employee"}, {financeID, "Finance"}} {
		if _, err := f.pool.Exec(ctx, `INSERT INTO employees(id,role) VALUES($1,$2)`, row.id, row.role); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.pool.Exec(ctx, `UPDATE employees SET manager_id=$1 WHERE id=$2`, rmID, f.employee1); err != nil {
		t.Fatal(err)
	}
	expenseID := f.createDraft(t, f.employee1, "Lifecycle")
	router := expenseTestRouter(f)
	res := expenseRequest(t, router, http.MethodPost, "/expenses/claims", f.employee1, fmt.Sprintf(`{"expense_ids":[%q]}`, expenseID))
	if res.Code != http.StatusCreated {
		t.Fatalf("submit status=%d body=%s", res.Code, res.Body.String())
	}
	var envelope struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &envelope); err != nil || envelope.Data.ID == "" {
		t.Fatalf("claim response=%s err=%v", res.Body.String(), err)
	}
	claimID := envelope.Data.ID
	for _, step := range []struct{ actor string }{{rmID}, {financeID}} {
		res = expenseRequest(t, router, http.MethodPatch, "/expenses/claims/"+claimID+"/approve", step.actor, `{"action":"APPROVED","comment":"ok"}`)
		if res.Code != http.StatusOK {
			t.Fatalf("approve actor=%s status=%d body=%s", step.actor, res.Code, res.Body.String())
		}
	}
	res = expenseRequest(t, router, http.MethodPatch, "/expenses/claims/"+claimID+"/pay", financeID, `{"paymentDate":"2026-12-17","paymentReference":"UTR-123"}`)
	if res.Code != http.StatusOK {
		t.Fatalf("pay status=%d body=%s", res.Code, res.Body.String())
	}
	var status, reference string
	if err := f.pool.QueryRow(ctx, `SELECT overall_status,payment_reference FROM expense_claims WHERE id=$1`, claimID).Scan(&status, &reference); err != nil || status != "PAID" || reference != "UTR-123" {
		t.Fatalf("overall_status=%s reference=%s err=%v", status, reference, err)
	}
}

func TestReceiptUpload10MBLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewHandler(NewService(nil, nil))
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("doc_category", "TRAVEL")
	file, err := writer.CreateFormFile("file", "large.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.Copy(file, bytes.NewReader(bytes.Repeat([]byte{'x'}, 11<<20))); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/expenses/receipts/upload", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = req
	ctx.Set("claims", Claims{EmployeeID: uuid.NewString()})
	h.UploadReceipt(ctx)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestClaimOwnershipGuard(t *testing.T) {
	f := newExpenseDBFixture(t)
	ctx := context.Background()
	rmID := uuid.NewString()
	if _, err := f.pool.Exec(ctx, `INSERT INTO employees(id,role) VALUES($1,'Employee')`, rmID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE employees SET manager_id=$1 WHERE id=$2`, rmID, f.employee1); err != nil {
		t.Fatal(err)
	}
	id := f.createDraft(t, f.employee1, "Owned")
	claim, err := f.repo.SubmitClaim(ctx, f.employee1, parseExpenseIDs(t, id))
	if err != nil {
		t.Fatal(err)
	}
	res := expenseRequest(t, expenseTestRouter(f), http.MethodPatch, "/expenses/claims/"+claim.ID+"/approve", f.employee2, `{"action":"APPROVED"}`)
	if res.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
}

func TestAdvanceWorkflow(t *testing.T) {
	f := newExpenseDBFixture(t)
	ctx := context.Background()
	rmID, financeID := uuid.NewString(), uuid.NewString()
	for _, row := range []struct{ id, role string }{{rmID, "Employee"}, {financeID, "Finance"}} {
		if _, err := f.pool.Exec(ctx, `INSERT INTO employees(id,role) VALUES($1,$2)`, row.id, row.role); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.pool.Exec(ctx, `UPDATE employees SET manager_id=$1 WHERE id=$2`, rmID, f.employee1); err != nil {
		t.Fatal(err)
	}
	router := expenseTestRouter(f)
	res := expenseRequest(t, router, http.MethodPost, "/expenses/advances", f.employee1, `{"purpose":"Travel","amount":100,"currency":"INR","dateRequired":"2026-12-31"}`)
	if res.Code != http.StatusCreated {
		t.Fatalf("create advance status=%d body=%s", res.Code, res.Body.String())
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &created); err != nil || created.Data.ID == "" {
		t.Fatalf("body=%s err=%v", res.Body.String(), err)
	}
	advanceID := created.Data.ID
	for _, actor := range []string{rmID, financeID} {
		res = expenseRequest(t, router, http.MethodPatch, "/expenses/advances/"+advanceID+"/approve", actor, `{"action":"APPROVED"}`)
		if res.Code != http.StatusOK {
			t.Fatalf("advance approval actor=%s status=%d body=%s", actor, res.Code, res.Body.String())
		}
	}
	claimID := uuid.NewString()
	if _, err := f.pool.Exec(ctx, `INSERT INTO expense_claims(id,employee_id,status,overall_status) VALUES($1,$2,'APPROVED','APPROVED')`, claimID, f.employee1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO expense_items(employee_id,claim_id,category_id,title,expense_date,currency,amount_original,exchange_rate,status) VALUES($1,$2,$3,'settlement',CURRENT_DATE,'INR',100,1,'APPROVED')`, f.employee1, claimID, f.category); err != nil {
		t.Fatal(err)
	}
	res = expenseRequest(t, router, http.MethodPost, "/expenses/advances/"+advanceID+"/settle", f.employee1, fmt.Sprintf(`{"claimId":%q}`, claimID))
	if res.Code != http.StatusOK {
		t.Fatalf("settle status=%d body=%s", res.Code, res.Body.String())
	}
	var status string
	if err := f.pool.QueryRow(ctx, `SELECT status::text FROM expense_advances WHERE id=$1`, advanceID).Scan(&status); err != nil || status != "SETTLED" {
		t.Fatalf("status=%s err=%v", status, err)
	}
}

func TestPartialSettlement(t *testing.T) {
	f := newExpenseDBFixture(t)
	ctx := context.Background()
	advanceID, claimID := uuid.NewString(), uuid.NewString()
	if _, err := f.pool.Exec(ctx, `INSERT INTO expense_advances(id,employee_id,status,currency,amount,purpose,settlement_deadline,approved_amount_inr) VALUES($1,$2,'APPROVED','INR',100,'Travel',CURRENT_DATE,100)`, advanceID, f.employee1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO expense_claims(id,employee_id,status,overall_status) VALUES($1,$2,'APPROVED','APPROVED')`, claimID, f.employee1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO expense_items(employee_id,claim_id,category_id,title,expense_date,currency,amount_original,exchange_rate,status) VALUES($1,$2,$3,'partial',CURRENT_DATE,'INR',50,1,'APPROVED')`, f.employee1, claimID, f.category); err != nil {
		t.Fatal(err)
	}
	res := expenseRequest(t, expenseTestRouter(f), http.MethodPost, "/expenses/advances/"+advanceID+"/settle", f.employee1, fmt.Sprintf(`{"claimId":%q}`, claimID))
	if res.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
	var status string
	var settled float64
	if err := f.pool.QueryRow(ctx, `SELECT status::text,settled_amount_inr FROM expense_advances WHERE id=$1`, advanceID).Scan(&status, &settled); err != nil || status != "PARTIALLY_SETTLED" || settled != 50 {
		t.Fatalf("status=%s settled=%v err=%v", status, settled, err)
	}
}

func TestDraftOnlyDelete(t *testing.T) {
	f := newExpenseDBFixture(t)
	id := f.createDraft(t, f.employee1, "Submitted")
	if _, err := f.pool.Exec(context.Background(), `UPDATE expense_items SET status='SUBMITTED' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	res := expenseRequest(t, expenseTestRouter(f), http.MethodDelete, "/expenses/"+id, f.employee1, "")
	if res.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
}

func TestCurrencyConversion(t *testing.T) {
	f := newExpenseDBFixture(t)
	router := expenseTestRouter(f)
	body := fmt.Sprintf(`{"category_id":%q,"title":"USD item","expense_date":"2026-12-17","currency":"USD","amount_original":100,"exchange_rate":83.5}`, f.category)
	res := expenseRequest(t, router, http.MethodPost, "/expenses", f.employee1, body)
	if res.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", res.Code, res.Body.String())
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &created); err != nil || created.Data.ID == "" {
		t.Fatalf("body=%s err=%v", res.Body.String(), err)
	}
	var amount float64
	if err := f.pool.QueryRow(context.Background(), `SELECT amount_inr FROM expense_items WHERE id=$1`, created.Data.ID).Scan(&amount); err != nil || amount != 8350 {
		t.Fatalf("amount_inr=%v err=%v", amount, err)
	}
}
