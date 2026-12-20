package leave

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ApprovalLeaveDTO struct {
	ID             string  `json:"id"`
	EmployeeID     string  `json:"employeeId"`
	EmployeeName   string  `json:"employeeName"`
	LeaveTypeID    string  `json:"leaveTypeId"`
	LeaveTypeCode  string  `json:"leaveTypeCode"`
	LeaveTypeName  string  `json:"leaveTypeName"`
	StartDate      string  `json:"startDate"`
	EndDate        string  `json:"endDate"`
	TotalDays      float64 `json:"total_days"`
	HalfDay        bool    `json:"halfDay"`
	HalfDaySession string  `json:"halfDaySession,omitempty"`
	Reason         string  `json:"reason"`
	Status         string  `json:"status"`
	RMStatus       string  `json:"rm_status"`
	HRStatus       string  `json:"hr_status"`
	MDStatus       string  `json:"md_status"`
	CreatedAt      string  `json:"createdAt"`
}

func (h *Handler) RegisterExtraRoutes(router gin.IRoutes, db *pgxpool.Pool) {
	router.GET("/leave/team", h.GetTeam(db))
	router.POST("/leave/admin/accrue", h.AccrueQuarterly(db))
	router.POST("/leave/admin/year-end", h.YearEnd(db))
	router.GET("/leave/approved", h.GetApproved(db))
	router.GET("/leave/policy/:leaveTypeId", h.GetPolicyLedger(db))
	router.GET("/approvals/leaves/:level", h.GetApprovalInbox(db))
	router.POST("/approvals/leaves/:level/:id/:decision", h.DecideApproval(db))
}

func (h *Handler) YearEnd(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		var allowed bool
		if err := db.QueryRow(c.Request.Context(), `SELECT EXISTS(SELECT 1 FROM employees WHERE id=$1 AND (UPPER(employment_context_role)='HR_ADMIN' OR LOWER(role) IN ('admin','hr admin','hr manager','hr')))`, claims.EmployeeID).Scan(&allowed); err != nil {
			internalError(c)
			return
		}
		if !allowed {
			c.AbortWithStatusJSON(http.StatusForbidden, StandardResponse{Code: 40301, Message: "HR role is required"})
			return
		}
		count, err := h.service.YearEndReset(c.Request.Context())
		if err != nil {
			internalError(c)
			return
		}
		if err := DispatchYearEndComplete(c.Request.Context(), db); err != nil {
			internalError(c)
			return
		}
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Year-end leave reset completed", Data: gin.H{"updated": count}})
	}
}

// GetTeam returns paginated requests belonging to the authenticated manager's reports.
func (h *Handler) GetTeam(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		page, err := queryInt(c, "page", 1)
		if err != nil || page < 1 {
			badRequest(c)
			return
		}
		limit, err := queryInt(c, "limit", 20)
		if err != nil || limit < 1 || limit > 100 {
			badRequest(c)
			return
		}
		employeeID := c.Query("employeeId")
		ctx := c.Request.Context()
		if employeeID != "" {
			var owns bool
			if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM employees WHERE id=$1 AND manager_id=$2)`, employeeID, claims.EmployeeID).Scan(&owns); err != nil {
				internalError(c)
				return
			}
			if !owns {
				c.AbortWithStatusJSON(http.StatusForbidden, StandardResponse{Code: 40301, Message: "Employee is not a direct report"})
				return
			}
		}
		where := []string{"e.manager_id=$1"}
		args := []any{claims.EmployeeID}
		if employeeID != "" {
			args = append(args, employeeID)
			where = append(where, fmt.Sprintf("lr.employee_id=$%d", len(args)))
		}
		if from := c.Query("from"); from != "" {
			args = append(args, from)
			where = append(where, fmt.Sprintf("lr.from_date >= $%d::date", len(args)))
		}
		if to := c.Query("to"); to != "" {
			args = append(args, to)
			where = append(where, fmt.Sprintf("lr.to_date <= $%d::date", len(args)))
		}
		if status := c.Query("status"); status != "" {
			args = append(args, strings.ToUpper(status))
			where = append(where, fmt.Sprintf("lr.status=$%d::leave_status", len(args)))
		}
		if typ := c.Query("type"); typ != "" {
			args = append(args, typ)
			where = append(where, fmt.Sprintf("(lt.code=$%d OR lt.id::text=$%d)", len(args), len(args)))
		}
		clause := strings.Join(where, " AND ")
		var total int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM leave_requests lr JOIN employees e ON e.id=lr.employee_id JOIN leave_types lt ON lt.id=lr.leave_type_id WHERE `+clause, args...).Scan(&total); err != nil {
			internalError(c)
			return
		}
		args = append(args, limit, (page-1)*limit)
		rows, err := db.Query(ctx, `SELECT lr.id::text,lr.employee_id::text,lr.leave_type_id::text,lt.code,lt.name,lr.from_date::text,lr.to_date::text,lr.days,lr.status::text,lr.reason,lr.created_at::text FROM leave_requests lr JOIN employees e ON e.id=lr.employee_id JOIN leave_types lt ON lt.id=lr.leave_type_id WHERE `+clause+fmt.Sprintf(" ORDER BY lr.created_at DESC LIMIT $%d OFFSET $%d", len(args)-1, len(args)), args...)
		if err != nil {
			internalError(c)
			return
		}
		defer rows.Close()
		items := make([]LeaveRequestDTO, 0)
		for rows.Next() {
			var item LeaveRequestDTO
			if err := rows.Scan(&item.ID, &item.EmployeeID, &item.LeaveTypeID, &item.LeaveTypeCode, &item.LeaveTypeName, &item.FromDate, &item.ToDate, &item.Days, &item.Status, &item.Reason, &item.CreatedAt); err != nil {
				internalError(c)
				return
			}
			items = append(items, item)
		}
		if rows.Err() != nil {
			internalError(c)
			return
		}
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: items, Meta: &Meta{Page: page, Total: total, Limit: limit}})
	}
}

func (h *Handler) GetApproved(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		rows, err := db.Query(c.Request.Context(), `
			SELECT lr.id::text, lr.employee_id::text, lr.leave_type_id::text, lt.code, lt.name,
			       to_char(lr.from_date, 'YYYY-MM-DD'), to_char(lr.to_date, 'YYYY-MM-DD'),
			       lr.days, lr.status::text, lr.reason, to_char(lr.created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
			FROM leave_requests lr
			JOIN leave_types lt ON lt.id = lr.leave_type_id
			WHERE lr.employee_id = $1 AND lr.status = 'APPROVED'
			ORDER BY lr.from_date DESC`, claims.EmployeeID)
		if err != nil {
			internalError(c)
			return
		}
		defer rows.Close()

		items := make([]LeaveRequestDTO, 0)
		for rows.Next() {
			var item LeaveRequestDTO
			if err := rows.Scan(&item.ID, &item.EmployeeID, &item.LeaveTypeID, &item.LeaveTypeCode, &item.LeaveTypeName, &item.FromDate, &item.ToDate, &item.Days, &item.Status, &item.Reason, &item.CreatedAt); err != nil {
				internalError(c)
				return
			}
			items = append(items, item)
		}
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: items})
	}
}

func (h *Handler) GetPolicyLedger(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		items, err := h.service.GetPolicyLog(c.Request.Context(), claims.EmployeeID, c.Param("leaveTypeId"))
		if err != nil {
			internalError(c)
			return
		}
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: items})
	}
}

func (h *Handler) AccrueQuarterly(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		var allowed bool
		if err := db.QueryRow(c.Request.Context(), `SELECT EXISTS(SELECT 1 FROM employees WHERE id=$1 AND (UPPER(employment_context_role)='HR_ADMIN' OR LOWER(role) IN ('admin','hr admin','hr manager','hr')))`, claims.EmployeeID).Scan(&allowed); err != nil {
			internalError(c)
			return
		}
		if !allowed {
			c.AbortWithStatusJSON(http.StatusForbidden, StandardResponse{Code: 40301, Message: "HR role is required"})
			return
		}
		count, err := h.service.AccrueQuarterly(c.Request.Context(), claims.EmployeeID)
		if err != nil {
			internalError(c)
			return
		}
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Quarterly accrual completed", Data: gin.H{"updated": count}})
	}
}

func (h *Handler) GetApprovalInbox(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		level := strings.ToLower(c.Param("level"))
		if level != "rm" && level != "hr" && level != "md" {
			c.JSON(http.StatusNotFound, gin.H{"message": "Invalid approval level"})
			return
		}

		where := "lr.employee_id <> $1"
		switch level {
		case "rm":
			where += " AND e.manager_id = $1 AND lr.rm_status = 'PENDING' AND lr.status = 'PENDING'"
		case "hr":
			where += " AND lr.hr_status = 'PENDING' AND lr.status = 'PENDING'"
		case "md":
			where += " AND lr.status = 'PENDING'"
		}

		rows, err := db.Query(c.Request.Context(), `
			SELECT lr.id::text, COALESCE(e.employee_code, lr.employee_id::text),
			       TRIM(COALESCE(e.first_name,'') || ' ' || COALESCE(e.last_name,'')),
			       lr.leave_type_id::text, lt.code, lt.name,
			       to_char(lr.from_date, 'YYYY-MM-DD'), to_char(lr.to_date, 'YYYY-MM-DD'),
			       lr.days, lr.is_half_day, COALESCE(lr.half_day_session::text, ''), lr.reason,
			       lr.status::text, lr.rm_status, lr.hr_status, lr.md_status,
			       to_char(lr.created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
			FROM leave_requests lr
			JOIN employees e ON e.id = lr.employee_id
			JOIN leave_types lt ON lt.id = lr.leave_type_id
			WHERE `+where+`
			ORDER BY lr.created_at DESC
			LIMIT 100`, claims.EmployeeID)
		if err != nil {
			internalError(c)
			return
		}
		defer rows.Close()

		items := make([]ApprovalLeaveDTO, 0)
		for rows.Next() {
			var item ApprovalLeaveDTO
			if err := rows.Scan(
				&item.ID, &item.EmployeeID, &item.EmployeeName,
				&item.LeaveTypeID, &item.LeaveTypeCode, &item.LeaveTypeName,
				&item.StartDate, &item.EndDate, &item.TotalDays, &item.HalfDay, &item.HalfDaySession,
				&item.Reason, &item.Status, &item.RMStatus, &item.HRStatus, &item.MDStatus, &item.CreatedAt,
			); err != nil {
				internalError(c)
				return
			}
			items = append(items, item)
		}
		c.JSON(http.StatusOK, gin.H{
			"data": items,
			"pagination": gin.H{
				"page":       1,
				"limit":      len(items),
				"total":      len(items),
				"totalPages": 1,
			},
		})
	}
}

func (h *Handler) DecideApproval(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		level := strings.ToLower(c.Param("level"))
		decision := strings.ToLower(c.Param("decision"))
		if (level != "rm" && level != "hr" && level != "md") || (decision != "approve" && decision != "reject") {
			c.JSON(http.StatusNotFound, gin.H{"message": "Invalid approval action"})
			return
		}
		var body struct {
			Reason string `json:"reason"`
		}
		_ = c.ShouldBindJSON(&body)

		ctx := c.Request.Context()
		tx, err := db.BeginTx(ctx, pgx.TxOptions{})
		if err != nil {
			internalError(c)
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()

		var ownerID, leaveTypeID, leaveCode, status, rmStatus, hrStatus, mdStatus string
		var days float64
		var year int
		err = tx.QueryRow(ctx, `
			SELECT lr.employee_id::text, lr.leave_type_id::text, lt.code, lr.days, EXTRACT(YEAR FROM lr.from_date)::int,
			       lr.status::text, lr.rm_status, lr.hr_status, lr.md_status
			FROM leave_requests lr JOIN leave_types lt ON lt.id=lr.leave_type_id WHERE lr.id = $1 FOR UPDATE OF lr`, c.Param("id"),
		).Scan(&ownerID, &leaveTypeID, &leaveCode, &days, &year, &status, &rmStatus, &hrStatus, &mdStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"message": "Leave request not found"})
			return
		}
		if err != nil {
			internalError(c)
			return
		}
		if status != "PENDING" {
			c.JSON(http.StatusConflict, gin.H{"message": "Only pending leave requests can be decided"})
			return
		}

		nextStatus := "PENDING"
		dualApproval := leaveCode == "EL" && days > 5
		if decision == "reject" {
			nextStatus = "REJECTED"
			switch level {
			case "rm":
				rmStatus = "REJECTED"
			case "hr":
				hrStatus = "REJECTED"
			case "md":
				mdStatus = "REJECTED"
			}
			_, err = tx.Exec(ctx, `
				UPDATE leave_balances SET pending = GREATEST(0, pending - $1), updated_at = NOW()
				WHERE employee_id = $2 AND leave_type_id = $3 AND year = $4`,
				days, ownerID, leaveTypeID, year)
			if err == nil {
				_, err = tx.Exec(ctx, `INSERT INTO leave_policy_log(leave_type_id,leave_type_code,changed_by,action,event_type,change_days,balance_after) SELECT $1,code,$2,'CANCELLATION','CANCELLATION',$3,(SELECT allocated+carry_forward-used-pending FROM leave_balances WHERE employee_id=$2 AND leave_type_id=$1 AND year=$4) FROM leave_types WHERE id=$1`, leaveTypeID, ownerID, days, year)
			}
		} else {
			switch level {
			case "rm":
				rmStatus = "APPROVED"
			case "hr":
				if !dualApproval || rmStatus != "APPROVED" {
					c.JSON(http.StatusConflict, gin.H{"message": "HR approval is only available after manager approval for EL over five days"})
					return
				}
				hrStatus = "APPROVED"
			case "md":
				mdStatus = "APPROVED"
			}
			if (dualApproval && rmStatus == "APPROVED" && hrStatus == "APPROVED") || (!dualApproval && level == "rm") || level == "md" || level == "hr" {
				nextStatus = "APPROVED"
				if !dualApproval {
					hrStatus = "NOT_REQUIRED"
				}
				_, err = tx.Exec(ctx, `
					UPDATE leave_balances
					SET pending = GREATEST(0, pending - $1), used = used + $1, updated_at = NOW()
					WHERE employee_id = $2 AND leave_type_id = $3 AND year = $4 AND pending >= $1`,
					days, ownerID, leaveTypeID, year)
			}
		}
		if err != nil {
			internalError(c)
			return
		}

		var reason sql.NullString
		reason.String = strings.TrimSpace(body.Reason)
		if _, err := tx.Exec(ctx, `
			UPDATE leave_requests
			SET status = $1::leave_status, rm_status = $2, hr_status = $3, md_status = $4,
			    reviewer_id = $5, reviewed_at = NOW(), review_comment = $6, updated_at = NOW()
			WHERE id = $7`,
			nextStatus, rmStatus, hrStatus, mdStatus, claims.EmployeeID, reason.String, c.Param("id"),
		); err != nil {
			internalError(c)
			return
		}

		if err := tx.Commit(ctx); err != nil {
			internalError(c)
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"id":        c.Param("id"),
			"status":    nextStatus,
			"rm_status": rmStatus,
			"hr_status": hrStatus,
			"md_status": mdStatus,
		})
	}
}
