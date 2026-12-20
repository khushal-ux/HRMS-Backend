// Package expenses contains PostgreSQL access for expense management.
package expenses

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ExpenseItemDTO struct {
	ID             string  `db:"id" json:"id"`
	CategoryID     string  `db:"category_id" json:"category_id"`
	CategoryName   string  `db:"category_name" json:"category_name"`
	Title          string  `db:"title" json:"title"`
	ExpenseDate    string  `db:"expense_date" json:"expense_date"`
	Currency       string  `db:"currency" json:"currency"`
	AmountOriginal float64 `db:"amount_original" json:"amount_original"`
	ExchangeRate   float64 `db:"exchange_rate" json:"exchange_rate"`
	AmountBase     float64 `db:"amount_base" json:"amount_base"`
	AmountINR      float64 `db:"amount_inr" json:"amount_inr"`
	Comment        string  `db:"comment" json:"comment"`
	ReceiptURL     string  `db:"receipt_url" json:"receipt_url"`
	Status         string  `db:"status" json:"status"`
}

type CategoryDTO struct {
	ID          string `db:"id" json:"id"`
	Name        string `db:"name" json:"name"`
	Description string `db:"description" json:"description"`
}

type ClaimDTO struct {
	ID          string `json:"id"`
	EmployeeID  string `json:"employee_id"`
	Status      string `json:"status"`
	Title       string `json:"title"`
	Comment     string `json:"comment"`
	SubmittedAt string `json:"submitted_at"`
	CreatedAt   string `json:"created_at"`
}

type ClaimSummaryDTO = ClaimDTO

type CatSummary struct {
	CategoryID string  `json:"category_id"`
	Category   string  `json:"category"`
	TotalINR   float64 `json:"total_inr"`
}
type EmpSummary struct {
	EmployeeID string  `json:"employee_id"`
	Employee   string  `json:"employee"`
	TotalINR   float64 `json:"total_inr"`
}
type MonthTotal struct {
	Month    string  `json:"month"`
	TotalINR float64 `json:"total_inr"`
}
type ReportsDTO struct {
	TotalByCategory []CatSummary `json:"total_by_category"`
	TotalByEmployee []EmpSummary `json:"total_by_employee"`
	MonthlyTrend    []MonthTotal `json:"monthly_trend"`
}

type Repository struct{ db *pgxpool.Pool }

type OverdueAdvance struct {
	EmployeeID string
	ManagerID  string
}

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

func (r *Repository) OverdueAdvances(ctx context.Context) ([]OverdueAdvance, error) {
	rows, err := r.db.Query(ctx, `
		SELECT ea.employee_id::text, COALESCE(e.manager_id::text,'')
		FROM expense_advances ea
		JOIN employees e ON e.id=ea.employee_id
		WHERE ea.status='APPROVED'
		  AND ea.settlement_deadline < NOW()
		  AND ea.settled_amount_inr < ea.approved_amount_inr
		ORDER BY ea.settlement_deadline, ea.id`)
	if err != nil {
		return nil, fmt.Errorf("query overdue expense advances: %w", err)
	}
	defer rows.Close()
	out := make([]OverdueAdvance, 0)
	for rows.Next() {
		var item OverdueAdvance
		if err := rows.Scan(&item.EmployeeID, &item.ManagerID); err != nil {
			return nil, fmt.Errorf("scan overdue expense advance: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate overdue expense advances: %w", err)
	}
	return out, nil
}

func (r *Repository) Create(ctx context.Context, employeeID string, req CreateExpenseRequest) (string, error) {
	var id string
	err := r.db.QueryRow(ctx, `INSERT INTO expense_items(employee_id,category_id,title,expense_date,currency,amount_original,exchange_rate,comment,receipt_url,status) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'DRAFT') RETURNING id`, employeeID, req.CategoryID, req.Title, req.ExpenseDate, req.Currency, req.AmountOriginal, req.ExchangeRate, req.Comment, req.ReceiptURL).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("insert expense item: %w", err)
	}
	return id, nil
}

func (r *Repository) List(ctx context.Context, employeeID, status string) ([]ExpenseItemDTO, error) {
	query := `SELECT ei.id,ei.category_id,ec.name AS category_name,ei.title,ei.expense_date::text,ei.currency,ei.amount_original,ei.exchange_rate,ei.amount_base,ei.amount_inr,ei.comment,ei.receipt_url,ei.status::text FROM expense_items ei JOIN expense_categories ec ON ec.id=ei.category_id WHERE ei.employee_id=$1`
	args := []any{employeeID}
	if status != "" {
		query += ` AND ei.status=$2`
		args = append(args, status)
	}
	query += ` ORDER BY ei.expense_date DESC,ei.created_at DESC`
	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query expenses: %w", err)
	}
	defer rows.Close()
	items, err := pgx.CollectRows(rows, pgx.RowToStructByName[ExpenseItemDTO])
	if err != nil {
		return nil, fmt.Errorf("collect expenses: %w", err)
	}
	return items, nil
}

func (r *Repository) Categories(ctx context.Context) ([]CategoryDTO, error) {
	rows, err := r.db.Query(ctx, `SELECT id,name,description FROM expense_categories WHERE is_active=true ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("query expense categories: %w", err)
	}
	defer rows.Close()
	items, err := pgx.CollectRows(rows, pgx.RowToStructByName[CategoryDTO])
	if err != nil {
		return nil, fmt.Errorf("collect expense categories: %w", err)
	}
	return items, nil
}

func (r *Repository) Reports(ctx context.Context, filters map[string]string) (ReportsDTO, error) {
	where := make([]string, 0, 5)
	args := make([]any, 0, 5)
	add := func(expression string, value any) {
		args = append(args, value)
		where = append(where, fmt.Sprintf(expression, len(args)))
	}
	if v := filters["from"]; v != "" {
		add("ei.expense_date >= $%d::date", v)
	}
	if v := filters["to"]; v != "" {
		add("ei.expense_date <= $%d::date", v)
	}
	if v := filters["employeeId"]; v != "" {
		add("ei.employee_id = $%d::uuid", v)
	}
	if v := filters["categoryId"]; v != "" {
		add("ei.category_id = $%d::uuid", v)
	}
	if v := filters["status"]; v != "" {
		add("ei.status = $%d::expense_claim_status", strings.ToUpper(v))
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}
	var out ReportsDTO
	out.TotalByCategory = make([]CatSummary, 0)
	out.TotalByEmployee = make([]EmpSummary, 0)
	out.MonthlyTrend = make([]MonthTotal, 0)
	queries := []struct {
		sql  string
		scan func(pgx.Rows) error
	}{
		{`SELECT ec.id::text,ec.name,COALESCE(SUM(ei.amount_inr),0) FROM expense_items ei JOIN expense_categories ec ON ec.id=ei.category_id` + clause + ` GROUP BY ec.id,ec.name ORDER BY 3 DESC`, func(rows pgx.Rows) error {
			for rows.Next() {
				var item CatSummary
				if err := rows.Scan(&item.CategoryID, &item.Category, &item.TotalINR); err != nil {
					return err
				}
				out.TotalByCategory = append(out.TotalByCategory, item)
			}
			return rows.Err()
		}},
		{`SELECT e.id::text,TRIM(COALESCE(e.first_name,'')||' '||COALESCE(e.last_name,'')),COALESCE(SUM(ei.amount_inr),0) FROM expense_items ei JOIN employees e ON e.id=ei.employee_id` + clause + ` GROUP BY e.id,e.first_name,e.last_name ORDER BY 3 DESC`, func(rows pgx.Rows) error {
			for rows.Next() {
				var item EmpSummary
				if err := rows.Scan(&item.EmployeeID, &item.Employee, &item.TotalINR); err != nil {
					return err
				}
				out.TotalByEmployee = append(out.TotalByEmployee, item)
			}
			return rows.Err()
		}},
		{`SELECT to_char(ei.expense_date,'YYYY-MM'),COALESCE(SUM(ei.amount_inr),0) FROM expense_items ei` + clause + ` GROUP BY 1 ORDER BY 1`, func(rows pgx.Rows) error {
			for rows.Next() {
				var item MonthTotal
				if err := rows.Scan(&item.Month, &item.TotalINR); err != nil {
					return err
				}
				out.MonthlyTrend = append(out.MonthlyTrend, item)
			}
			return rows.Err()
		}},
	}
	for _, query := range queries {
		rows, err := r.db.Query(ctx, query.sql, args...)
		if err != nil {
			return ReportsDTO{}, fmt.Errorf("query expense reports: %w", err)
		}
		err = query.scan(rows)
		rows.Close()
		if err != nil {
			return ReportsDTO{}, fmt.Errorf("read expense reports: %w", err)
		}
	}
	return out, nil
}

func (r *Repository) Owner(ctx context.Context, id string) (string, string, error) {
	var employeeID, status string
	err := r.db.QueryRow(ctx, `SELECT employee_id,status::text FROM expense_items WHERE id=$1`, id).Scan(&employeeID, &status)
	return employeeID, status, err
}

func (r *Repository) UpdateDraft(ctx context.Context, id, employeeID string, req UpdateExpenseRequest) error {
	tag, err := r.db.Exec(ctx, `UPDATE expense_items SET category_id=$1,title=$2,expense_date=$3,currency=$4,amount_original=$5,exchange_rate=$6,comment=$7,receipt_url=CASE WHEN $8='' THEN receipt_url ELSE $8 END,updated_at=NOW() WHERE id=$9 AND employee_id=$10 AND status='DRAFT'`, req.CategoryID, req.Title, req.ExpenseDate, req.Currency, req.AmountOriginal, req.ExchangeRate, req.Comment, req.ReceiptURL, id, employeeID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotDraft
	}
	return nil
}
func (r *Repository) DeleteDraft(ctx context.Context, id, employeeID string) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM expense_items WHERE id=$1 AND employee_id=$2 AND status='DRAFT'`, id, employeeID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotDraft
	}
	return nil
}

func (r *Repository) SubmitClaim(ctx context.Context, employeeID string, expenseIDs []uuid.UUID) (ClaimDTO, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return ClaimDTO{}, fmt.Errorf("begin expense claim: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	uuidIDs := expenseUUIDs(expenseIDs)

	// Lock every matching row in a stable order before validating any of them.
	// A concurrent claim for the same expense waits and then sees SUBMITTED.
	rows, err := tx.Query(ctx, `SELECT id::text,employee_id::text,status::text FROM expense_items WHERE id=ANY($1::uuid[]) ORDER BY id FOR UPDATE`, uuidIDs)
	if err != nil {
		return ClaimDTO{}, fmt.Errorf("lock expense items for claim: %w", err)
	}
	found := make(map[string]struct{}, len(expenseIDs))
	for rows.Next() {
		var id, ownerID, status string
		if err := rows.Scan(&id, &ownerID, &status); err != nil {
			rows.Close()
			return ClaimDTO{}, fmt.Errorf("scan expense item for claim: %w", err)
		}
		found[id] = struct{}{}
		if ownerID != employeeID {
			rows.Close()
			return ClaimDTO{}, ErrExpenseNotFound
		}
		if status != "DRAFT" {
			rows.Close()
			return ClaimDTO{}, ErrExpenseNotDraft
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return ClaimDTO{}, fmt.Errorf("iterate expense items for claim: %w", err)
	}
	rows.Close()
	if len(found) != len(expenseIDs) {
		return ClaimDTO{}, ErrExpenseNotFound
	}

	var claim ClaimDTO
	err = tx.QueryRow(ctx, `INSERT INTO expense_claims(employee_id,rm_id,status,overall_status,submitted_at) SELECT $1,manager_id,'SUBMITTED','PENDING',NOW() FROM employees WHERE id=$1 RETURNING id::text,employee_id::text,status::text,title,comment,submitted_at::text,created_at::text`, employeeID).Scan(&claim.ID, &claim.EmployeeID, &claim.Status, &claim.Title, &claim.Comment, &claim.SubmittedAt, &claim.CreatedAt)
	if err != nil {
		return ClaimDTO{}, fmt.Errorf("insert expense claim: %w", err)
	}
	tag, err := tx.Exec(ctx, `UPDATE expense_items SET status='SUBMITTED',claim_id=$2,updated_at=NOW() WHERE id=ANY($1::uuid[]) AND employee_id=$3 AND status='DRAFT'`, uuidIDs, claim.ID, employeeID)
	if err != nil {
		return ClaimDTO{}, fmt.Errorf("submit expense items: %w", err)
	}
	if tag.RowsAffected() != int64(len(expenseIDs)) {
		return ClaimDTO{}, fmt.Errorf("submit expense items: updated %d of %d rows", tag.RowsAffected(), len(expenseIDs))
	}
	if err := tx.Commit(ctx); err != nil {
		return ClaimDTO{}, fmt.Errorf("commit expense claim: %w", err)
	}
	return claim, nil
}

func (r *Repository) ListClaims(ctx context.Context, employeeID string, page, limit int) ([]ClaimSummaryDTO, int, error) {
	var total int
	if err := r.db.QueryRow(ctx, `SELECT count(*) FROM expense_claims WHERE employee_id=$1`, employeeID).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count expense claims: %w", err)
	}
	rows, err := r.db.Query(ctx, `SELECT id::text,employee_id::text,status::text,title,comment,COALESCE(submitted_at::text,''),created_at::text FROM expense_claims WHERE employee_id=$1 ORDER BY created_at DESC LIMIT $2 OFFSET $3`, employeeID, limit, (page-1)*limit)
	if err != nil {
		return nil, 0, fmt.Errorf("query expense claims: %w", err)
	}
	defer rows.Close()
	items := make([]ClaimSummaryDTO, 0)
	for rows.Next() {
		var item ClaimSummaryDTO
		if err := rows.Scan(&item.ID, &item.EmployeeID, &item.Status, &item.Title, &item.Comment, &item.SubmittedAt, &item.CreatedAt); err != nil {
			return nil, 0, fmt.Errorf("scan expense claim: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate expense claims: %w", err)
	}
	return items, total, nil
}

func expenseUUIDs(ids []uuid.UUID) pgtype.FlatArray[pgtype.UUID] {
	result := make(pgtype.FlatArray[pgtype.UUID], len(ids))
	for i, id := range ids {
		result[i] = pgtype.UUID{Bytes: [16]byte(id), Valid: true}
	}
	return result
}
