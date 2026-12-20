package expenses

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func (h *Handler) RegisterExtraRoutes(router gin.IRoutes, db *pgxpool.Pool) {
	router.GET("/expenses/advances", h.ListAdvances(db))
	router.POST("/expenses/advances", h.CreateAdvance(db))
	router.PATCH("/expenses/advances/:id/approve", AuditLogger("expense_advance_approval"), h.ApproveAdvance(db))
	router.GET("/expenses/admin/reports", h.AdminReports(db))
	router.GET("/approvals/expenses", h.PendingApprovals(db))
	router.POST("/approvals/expenses/:id/:decision", h.DecideExpenseItem(db))
	router.GET("/admin/approvals/expenses", h.PendingApprovals(db))
	router.POST("/admin/approvals/expenses/:id/:decision", h.DecideExpenseItem(db))
	router.PATCH("/expenses/claims/:id/finance/:decision", AuditLogger("expense_claim_finance_approval"), h.DecideClaimFinance(db))
	router.PATCH("/expenses/claims/:id/approve", AuditLogger("expense_claim_approval"), h.ApproveClaim(db))
	router.PATCH("/expenses/claims/:id/pay", AuditLogger("expense_claim_payment"), h.PayClaim(db))
	router.POST("/expenses/advances/:id/settle", h.SettleAdvance(db))
}

type ApproveRequest struct {
	Action  string `json:"action" binding:"required,oneof=APPROVED REJECTED approved rejected approve reject" validate:"required,oneof=APPROVED REJECTED approved rejected approve reject"`
	Comment string `json:"comment"`
}
type PayRequest struct {
	PaymentDate      string `json:"paymentDate" binding:"required" validate:"required,datetime=2006-01-02"`
	PaymentReference string `json:"paymentReference" binding:"required" validate:"required"`
}
type SettleRequest struct {
	ClaimID uuid.UUID `json:"claimId" binding:"required" validate:"required"`
}

func (h *Handler) ApproveClaim(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		var req ApproveRequest
		if err := c.ShouldBindJSON(&req); err != nil || validator.New().Struct(req) != nil {
			badRequest(c)
			return
		}
		action := strings.ToUpper(strings.TrimSpace(req.Action))
		if action == "APPROVE" {
			action = "APPROVED"
		}
		if action == "REJECT" {
			action = "REJECTED"
		}
		ctx, id := c.Request.Context(), c.Param("id")
		tx, err := db.Begin(ctx)
		if err != nil {
			failure(c)
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var employeeID, rmID, financeID, rmStatus string
		err = tx.QueryRow(ctx, `SELECT employee_id::text,COALESCE(rm_id::text,''),COALESCE(finance_user_id::text,''),rm_status FROM expense_claims WHERE id=$1 FOR UPDATE`, id).Scan(&employeeID, &rmID, &financeID, &rmStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40402, Message: "Claim not found", Data: nil})
			return
		}
		if err != nil {
			failure(c)
			return
		}
		var actorRole string
		if err = tx.QueryRow(ctx, `SELECT lower(role) FROM employees WHERE id=$1`, actor.EmployeeID).Scan(&actorRole); err != nil {
			failure(c)
			return
		}
		finance := strings.Contains(actorRole, "finance")
		if finance {
			if financeID != "" && financeID != actor.EmployeeID {
				c.JSON(http.StatusForbidden, StandardResponse{Code: 40301, Message: "Not authorized to approve this claim", Data: nil})
				return
			}
			var eligible bool
			if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM employees WHERE id=$1 AND lower(role) LIKE '%finance%')`, actor.EmployeeID).Scan(&eligible); err != nil {
				failure(c)
				return
			}
			if !eligible {
				c.JSON(http.StatusForbidden, StandardResponse{Code: 40301, Message: "Not authorized", Data: nil})
				return
			}
			if rmStatus != "APPROVED" {
				c.JSON(http.StatusConflict, StandardResponse{Code: 40902, Message: "RM approval is required first", Data: nil})
				return
			}
			if _, err = tx.Exec(ctx, `UPDATE expense_claims SET finance_status=$1,overall_status=$2,status=$2::expense_claim_status,reviewed_by=$3,reviewed_at=NOW(),review_comment=$4,updated_at=NOW() WHERE id=$5`, action, action, actor.EmployeeID, req.Comment, id); err != nil {
				failure(c)
				return
			}
			if action == "APPROVED" {
				if err = notifyTx(ctx, tx, "EventClaimFinanceApproved", employeeID); err != nil {
					failure(c)
					return
				}
			} else {
				if err = notifyTx(ctx, tx, "EventClaimRejected", employeeID); err != nil {
					failure(c)
					return
				}
			}
		} else {
			if rmID == "" || rmID != actor.EmployeeID {
				c.JSON(http.StatusForbidden, StandardResponse{Code: 40301, Message: "Not authorized to approve this claim", Data: nil})
				return
			}
			if _, err = tx.Exec(ctx, `UPDATE expense_claims SET rm_status=$1,reviewed_by=$2,reviewed_at=NOW(),review_comment=$3,overall_status=CASE WHEN $1='REJECTED' THEN 'REJECTED' ELSE 'PENDING' END,status=CASE WHEN $1='REJECTED' THEN 'REJECTED'::expense_claim_status ELSE status END,updated_at=NOW() WHERE id=$4`, action, actor.EmployeeID, req.Comment, id); err != nil {
				failure(c)
				return
			}
			if action == "REJECTED" {
				if err = notifyTx(ctx, tx, "EventClaimRejected", employeeID); err != nil {
					failure(c)
					return
				}
			} else {
				if _, err = tx.Exec(ctx, `UPDATE expense_claims SET finance_status='PENDING' WHERE id=$1`, id); err != nil {
					failure(c)
					return
				}
				if err = notifyFinanceTeam(ctx, tx, employeeID); err != nil {
					failure(c)
					return
				}
			}
		}
		if err = tx.Commit(ctx); err != nil {
			failure(c)
			return
		}
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Claim approval updated", Data: gin.H{"id": id, "action": action}})
	}
}

func notifyTx(ctx context.Context, tx pgx.Tx, event, employee string) error {
	payload := fmt.Sprintf(`{"event":%q,"employee_id":%q}`, event, employee)
	_, err := tx.Exec(ctx, `SELECT pg_notify('hrms_events',$1)`, payload)
	return err
}
func notifyFinanceTeam(ctx context.Context, tx pgx.Tx, employee string) error {
	rows, err := tx.Query(ctx, `SELECT id::text FROM employees WHERE lower(role) LIKE '%finance%'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var recipient string
		if err := rows.Scan(&recipient); err != nil {
			return err
		}
		if err := notifyTx(ctx, tx, "EventClaimRMApproved", recipient); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return nil
}

func (h *Handler) ListAdvances(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		rows, err := db.Query(c.Request.Context(), `
			SELECT ea.id::text, ea.employee_id::text,
			       TRIM(COALESCE(e.first_name,'') || ' ' || COALESCE(e.last_name,'')),
			       ea.purpose, ea.amount, ea.currency, ea.status::text,
			       to_char(ea.settlement_deadline, 'YYYY-MM-DD'),
			       to_char(ea.created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
			FROM expense_advances ea
			JOIN employees e ON e.id = ea.employee_id
			WHERE ea.employee_id = $1 OR EXISTS (
				SELECT 1 FROM employees actor WHERE actor.id = $1 AND LOWER(actor.role) IN ('admin', 'hr manager', 'hr admin', 'hr', 'manager')
			)
			ORDER BY ea.created_at DESC`, claims.EmployeeID)
		if err != nil {
			failure(c)
			return
		}
		defer rows.Close()

		type advDTO struct {
			ID                 string  `json:"id"`
			EmployeeID         string  `json:"employeeId"`
			EmployeeName       string  `json:"employeeName"`
			Purpose            string  `json:"purpose"`
			Amount             float64 `json:"amount"`
			Currency           string  `json:"currency"`
			Status             string  `json:"status"`
			SettlementDeadline string  `json:"settlement_deadline"`
			CreatedAt          string  `json:"createdAt"`
		}
		items := make([]advDTO, 0)
		for rows.Next() {
			var item advDTO
			if err := rows.Scan(&item.ID, &item.EmployeeID, &item.EmployeeName, &item.Purpose, &item.Amount, &item.Currency, &item.Status, &item.SettlementDeadline, &item.CreatedAt); err != nil {
				failure(c)
				return
			}
			items = append(items, item)
		}
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: items})
	}
}

func (h *Handler) CreateAdvance(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		var req struct {
			Purpose      string  `json:"purpose" binding:"required"`
			Amount       float64 `json:"amount" binding:"required,gt=0"`
			DateRequired string  `json:"dateRequired"`
			Currency     string  `json:"currency"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			badRequest(c)
			return
		}
		currency := strings.ToUpper(strings.TrimSpace(req.Currency))
		if len(currency) != 3 {
			currency = "INR"
		}
		deadline := strings.TrimSpace(req.DateRequired)
		if deadline == "" {
			deadline = "2026-12-31"
		}

		var id string
		err := db.QueryRow(c.Request.Context(), `
			INSERT INTO expense_advances (employee_id, rm_id, currency, amount, purpose, settlement_deadline)
			SELECT $1, manager_id, $2, $3, $4, $5::date FROM employees WHERE id=$1
			RETURNING id::text`,
			claims.EmployeeID, currency, req.Amount, req.Purpose, deadline,
		).Scan(&id)
		if err != nil {
			failure(c)
			return
		}
		c.JSON(http.StatusCreated, StandardResponse{Code: 0, Message: "Advance created", Data: gin.H{
			"id":                  id,
			"employeeId":          claims.EmployeeID,
			"purpose":             req.Purpose,
			"amount":              req.Amount,
			"currency":            currency,
			"status":              "PENDING",
			"settlement_deadline": deadline,
		}})
	}
}

func (h *Handler) ApproveAdvance(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		var req ApproveRequest
		if err := c.ShouldBindJSON(&req); err != nil || validator.New().Struct(req) != nil {
			badRequest(c)
			return
		}
		action := strings.ToUpper(strings.TrimSpace(req.Action))
		if action == "APPROVE" {
			action = "APPROVED"
		}
		if action == "REJECT" {
			action = "REJECTED"
		}
		ctx, id := c.Request.Context(), c.Param("id")
		tx, err := db.Begin(ctx)
		if err != nil {
			failure(c)
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var rmID, financeID, rmStatus string
		err = tx.QueryRow(ctx, `SELECT COALESCE(rm_id::text,''),COALESCE(finance_user_id::text,''),rm_status FROM expense_advances WHERE id=$1 FOR UPDATE`, id).Scan(&rmID, &financeID, &rmStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40403, Message: "Advance not found", Data: nil})
			return
		}
		if err != nil {
			failure(c)
			return
		}
		var role string
		if err = tx.QueryRow(ctx, `SELECT lower(role) FROM employees WHERE id=$1`, actor.EmployeeID).Scan(&role); err != nil {
			failure(c)
			return
		}
		if strings.Contains(role, "finance") {
			if financeID != "" && financeID != actor.EmployeeID {
				c.JSON(http.StatusForbidden, StandardResponse{Code: 40301, Message: "Not authorized to approve this advance", Data: nil})
				return
			}
			if rmStatus != "APPROVED" {
				c.JSON(http.StatusConflict, StandardResponse{Code: 40902, Message: "RM approval is required first", Data: nil})
				return
			}
			if _, err = tx.Exec(ctx, `UPDATE expense_advances SET finance_status=$1,finance_user_id=$2,status=CASE WHEN $1='APPROVED' THEN 'APPROVED'::expense_advance_status ELSE 'REJECTED'::expense_advance_status END,approved_amount_inr=CASE WHEN $1='APPROVED' THEN amount ELSE approved_amount_inr END,approved_by=$2,approved_at=NOW(),updated_at=NOW() WHERE id=$3`, action, actor.EmployeeID, id); err != nil {
				failure(c)
				return
			}
		} else {
			if rmID == "" || rmID != actor.EmployeeID {
				c.JSON(http.StatusForbidden, StandardResponse{Code: 40301, Message: "Not authorized to approve this advance", Data: nil})
				return
			}
			if _, err = tx.Exec(ctx, `UPDATE expense_advances SET rm_status=$1,status=CASE WHEN $1='REJECTED' THEN 'REJECTED'::expense_advance_status ELSE status END,updated_at=NOW() WHERE id=$2`, action, id); err != nil {
				failure(c)
				return
			}
		}
		if err = tx.Commit(ctx); err != nil {
			failure(c)
			return
		}
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Advance reviewed", Data: gin.H{"id": id, "action": action}})
	}
}

func (h *Handler) AdminReports(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		ctx := c.Request.Context()
		var allowed bool
		err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM employees WHERE id=$1 AND (lower(role) LIKE '%finance%' OR lower(role) LIKE '%hr%' OR lower(role) LIKE '%human resource%'))`, actor.EmployeeID).Scan(&allowed)
		if err != nil {
			failure(c)
			return
		}
		if !allowed {
			c.JSON(http.StatusForbidden, StandardResponse{Code: 40301, Message: "Not authorized to view expense reports", Data: nil})
			return
		}
		filters := map[string]string{}
		for _, key := range []string{"from", "to", "employeeId", "categoryId", "status"} {
			filters[key] = strings.TrimSpace(c.Query(key))
		}
		for _, key := range []string{"from", "to"} {
			if value := filters[key]; value != "" && !validDate(value) {
				badRequest(c)
				return
			}
		}
		if filters["from"] != "" && filters["to"] != "" && filters["from"] > filters["to"] {
			badRequest(c)
			return
		}
		for _, key := range []string{"employeeId", "categoryId"} {
			if value := filters[key]; value != "" {
				if _, err := uuid.Parse(value); err != nil {
					badRequest(c)
					return
				}
			}
		}
		if value := filters["status"]; value != "" {
			filters["status"] = strings.ToUpper(value)
			switch filters["status"] {
			case "DRAFT", "SUBMITTED", "APPROVED", "REJECTED", "PAID", "CANCELLED":
			default:
				badRequest(c)
				return
			}
		}
		report, err := h.service.Reports(ctx, filters)
		if err != nil {
			failure(c)
			return
		}
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: report})
	}
}

func (h *Handler) PendingApprovals(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		rows, err := db.Query(c.Request.Context(), `
			SELECT ei.id::text, ei.employee_id::text,
			       TRIM(COALESCE(e.first_name,'') || ' ' || COALESCE(e.last_name,'')),
			       ei.category_id::text, ei.title, to_char(ei.expense_date, 'YYYY-MM-DD'),
			       ei.currency, ei.amount_original, ei.exchange_rate, ei.comment, ei.receipt_url, ei.status::text
			FROM expense_items ei
			JOIN employees e ON e.id = ei.employee_id
			WHERE ei.employee_id <> $1 AND ei.status IN ('SUBMITTED', 'DRAFT')
			ORDER BY ei.created_at DESC`, claims.EmployeeID)
		if err != nil {
			failure(c)
			return
		}
		defer rows.Close()

		type approvalItem struct {
			ID           string  `json:"id"`
			EmployeeID   string  `json:"employeeId"`
			EmployeeName string  `json:"employeeName"`
			CategoryID   string  `json:"categoryId"`
			Title        string  `json:"title"`
			ExpenseDate  string  `json:"expenseDate"`
			Currency     string  `json:"currency"`
			Amount       float64 `json:"amount"`
			ExchangeRate float64 `json:"exchangeRate"`
			Comment      string  `json:"comment"`
			ReceiptURL   string  `json:"receiptUrl"`
			Status       string  `json:"status"`
		}
		items := make([]approvalItem, 0)
		for rows.Next() {
			var item approvalItem
			if err := rows.Scan(&item.ID, &item.EmployeeID, &item.EmployeeName, &item.CategoryID, &item.Title, &item.ExpenseDate, &item.Currency, &item.Amount, &item.ExchangeRate, &item.Comment, &item.ReceiptURL, &item.Status); err != nil {
				failure(c)
				return
			}
			item.Status = "Pending"
			items = append(items, item)
		}
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: items})
	}
}

func (h *Handler) DecideExpenseItem(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := claimsFrom(c); !ok {
			unauthorized(c)
			return
		}
		decision := strings.ToLower(c.Param("decision"))
		if decision != "approve" && decision != "reject" {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40401, Message: "Route not found", Data: nil})
			return
		}
		next := "APPROVED"
		if decision == "reject" {
			next = "REJECTED"
		}
		tag, err := db.Exec(c.Request.Context(), `UPDATE expense_items SET status = $1::expense_claim_status, updated_at = NOW() WHERE id = $2`, next, c.Param("id"))
		if err != nil {
			failure(c)
			return
		}
		if tag.RowsAffected() == 0 {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40401, Message: "Expense not found", Data: nil})
			return
		}
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Expense status updated", Data: gin.H{"id": c.Param("id"), "status": next}})
	}
}

func (h *Handler) DecideClaim(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		decision := strings.ToLower(c.Param("decision"))
		if decision != "approve" && decision != "reject" {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40401, Message: "Route not found", Data: nil})
			return
		}
		var body struct {
			Comment string `json:"comment"`
		}
		_ = c.ShouldBindJSON(&body)

		rmStatus := "APPROVED"
		claimStatus := "SUBMITTED"
		if decision == "reject" {
			rmStatus = "REJECTED"
			claimStatus = "REJECTED"
		}
		tag, err := db.Exec(c.Request.Context(), `
			UPDATE expense_claims
			SET rm_status = $1, status = $2::expense_claim_status, reviewed_by = $3, reviewed_at = NOW(), review_comment = $4, updated_at = NOW()
			WHERE id = $5`,
			rmStatus, claimStatus, claims.EmployeeID, strings.TrimSpace(body.Comment), c.Param("id"),
		)
		if err != nil {
			failure(c)
			return
		}
		if tag.RowsAffected() == 0 {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40402, Message: "Claim not found", Data: nil})
			return
		}
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Claim reviewed", Data: gin.H{"id": c.Param("id"), "rm_status": rmStatus, "status": claimStatus}})
	}
}

func (h *Handler) DecideClaimFinance(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		decision := strings.ToLower(c.Param("decision"))
		if decision != "approve" && decision != "reject" {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40401, Message: "Route not found", Data: nil})
			return
		}
		var body struct {
			Comment string `json:"comment"`
		}
		_ = c.ShouldBindJSON(&body)

		finStatus := "APPROVED"
		claimStatus := "APPROVED"
		if decision == "reject" {
			finStatus = "REJECTED"
			claimStatus = "REJECTED"
		}
		tag, err := db.Exec(c.Request.Context(), `
			UPDATE expense_claims
			SET finance_status = $1, status = $2::expense_claim_status, reviewed_by = $3, reviewed_at = NOW(), review_comment = $4, updated_at = NOW()
			WHERE id = $5`,
			finStatus, claimStatus, claims.EmployeeID, strings.TrimSpace(body.Comment), c.Param("id"),
		)
		if err != nil {
			failure(c)
			return
		}
		if tag.RowsAffected() == 0 {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40402, Message: "Claim not found", Data: nil})
			return
		}
		_, _ = db.Exec(c.Request.Context(), `UPDATE expense_items SET status = $1::expense_claim_status, updated_at = NOW() WHERE claim_id = $2`, claimStatus, c.Param("id"))
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Claim reviewed", Data: gin.H{"id": c.Param("id"), "finance_status": finStatus, "status": claimStatus}})
	}
}

func (h *Handler) PayClaim(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		var body PayRequest
		if err := c.ShouldBindJSON(&body); err != nil || validator.New().Struct(body) != nil || strings.TrimSpace(body.PaymentReference) == "" {
			badRequest(c)
			return
		}
		if _, err := time.Parse("2006-01-02", body.PaymentDate); err != nil {
			badRequest(c)
			return
		}
		ctx, id := c.Request.Context(), c.Param("id")
		var eligible bool
		err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM employees WHERE id=$1 AND lower(role) LIKE '%finance%')`, actor.EmployeeID).Scan(&eligible)
		if err != nil {
			failure(c)
			return
		}
		if !eligible {
			c.JSON(http.StatusForbidden, StandardResponse{Code: 40301, Message: "Not authorized to pay claims", Data: nil})
			return
		}
		tx, err := db.Begin(ctx)
		if err != nil {
			failure(c)
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var employeeID, financeStatus, paymentStatus string
		err = tx.QueryRow(ctx, `SELECT employee_id::text,finance_status,payment_status FROM expense_claims WHERE id=$1 FOR UPDATE`, id).Scan(&employeeID, &financeStatus, &paymentStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40402, Message: "Claim not found", Data: nil})
			return
		}
		if err != nil {
			failure(c)
			return
		}
		if financeStatus != "APPROVED" || paymentStatus != "UNPAID" {
			c.JSON(http.StatusConflict, StandardResponse{Code: 40902, Message: "Claim must be Finance-approved and unpaid.", Data: nil})
			return
		}
		if _, err = tx.Exec(ctx, `UPDATE expense_claims SET payment_status='PAID',payment_date=$1::date,payment_reference=$2,overall_status='PAID',status='PAID',updated_at=NOW() WHERE id=$3`, body.PaymentDate, strings.TrimSpace(body.PaymentReference), id); err != nil {
			failure(c)
			return
		}
		if err = notifyTx(ctx, tx, "EventExpensePaid", employeeID); err != nil {
			failure(c)
			return
		}
		if err = tx.Commit(ctx); err != nil {
			failure(c)
			return
		}
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Claim paid", Data: gin.H{"id": id, "status": "PAID", "paymentDate": body.PaymentDate, "paymentReference": strings.TrimSpace(body.PaymentReference)}})
	}
}

func (h *Handler) SettleAdvance(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		var req SettleRequest
		if err := c.ShouldBindJSON(&req); err != nil || validator.New().Struct(req) != nil || req.ClaimID == uuid.Nil {
			badRequest(c)
			return
		}
		ctx, id := c.Request.Context(), c.Param("id")
		tx, err := db.Begin(ctx)
		if err != nil {
			failure(c)
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var owner string
		var approved float64
		err = tx.QueryRow(ctx, `SELECT employee_id::text,approved_amount_inr FROM expense_advances WHERE id=$1 FOR UPDATE`, id).Scan(&owner, &approved)
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40403, Message: "Advance not found", Data: nil})
			return
		}
		if err != nil {
			failure(c)
			return
		}
		if owner != actor.EmployeeID {
			c.JSON(http.StatusForbidden, StandardResponse{Code: 40301, Message: "Not authorized to settle this advance", Data: nil})
			return
		}
		var claimEmployee string
		err = tx.QueryRow(ctx, `SELECT ec.employee_id::text FROM expense_claims ec WHERE ec.id=$1`, req.ClaimID).Scan(&claimEmployee)
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40402, Message: "Settlement claim not found", Data: nil})
			return
		}
		if err != nil {
			failure(c)
			return
		}
		if claimEmployee != owner {
			badRequest(c)
			return
		}
		var settled float64
		err = tx.QueryRow(ctx, `UPDATE expense_advances SET settlement_claim_id=$1,settled_amount_inr=COALESCE((SELECT SUM(ei.amount_inr) FROM expense_items ei JOIN expense_claims ec ON ec.id=ei.claim_id WHERE ec.employee_id=$2 AND ec.id=$1),0),status=CASE WHEN COALESCE((SELECT SUM(ei.amount_inr) FROM expense_items ei WHERE ei.claim_id=$1),0)>=$3 THEN 'SETTLED'::expense_advance_status ELSE 'PARTIALLY_SETTLED'::expense_advance_status END,settled_at=CASE WHEN COALESCE((SELECT SUM(ei.amount_inr) FROM expense_items ei WHERE ei.claim_id=$1),0)>=$3 THEN NOW() ELSE settled_at END,updated_at=NOW() WHERE id=$4 RETURNING settled_amount_inr`, req.ClaimID, owner, approved, id).Scan(&settled)
		if err != nil {
			failure(c)
			return
		}
		if err = tx.Commit(ctx); err != nil {
			failure(c)
			return
		}
		status := "PARTIALLY_SETTLED"
		if settled >= approved {
			status = "SETTLED"
		}
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Advance settlement updated", Data: gin.H{"id": id, "settled_amount_inr": settled, "status": status}})
	}
}
