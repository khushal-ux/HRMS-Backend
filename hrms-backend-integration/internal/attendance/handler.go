// Package attendance contains the HTTP handler, service, and repository for attendance tracking.
package attendance

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Session struct {
	ClockIn  string  `json:"clock_in"`
	ClockOut *string `json:"clock_out"`
}

type LogRecord struct {
	ID         string    `json:"id"`
	EmployeeID string    `json:"employee_id"`
	LogDate    string    `json:"log_date"`
	ClockIn    *string   `json:"clock_in"`
	ClockOut   *string   `json:"clock_out"`
	TotalHours float64   `json:"total_hours"`
	Status     string    `json:"status"`
	Sessions   []Session `json:"sessions"`
}

type PartialDayInput struct {
	RequestDate string `json:"request_date" binding:"required"`
	AbsenceType string `json:"absence_type" binding:"required"`
	StartTime   string `json:"start_time" binding:"required"`
	EndTime     string `json:"end_time" binding:"required"`
	Reason      string `json:"reason"`
}

type PartialDayRecord struct {
	ID              string  `json:"id"`
	EmployeeID      string  `json:"employee_id"`
	EmployeeName    string  `json:"employee_name,omitempty"`
	RequestDate     string  `json:"request_date"`
	AbsenceType     string  `json:"absence_type"`
	StartTime       string  `json:"start_time"`
	EndTime         string  `json:"end_time"`
	Reason          string  `json:"reason"`
	Status          string  `json:"status"`
	ReviewedBy      *string `json:"reviewed_by,omitempty"`
	RejectionReason *string `json:"rejection_reason,omitempty"`
	ReviewedAt      *string `json:"reviewed_at,omitempty"`
	CreatedAt       string  `json:"created_at"`
}

type RegularizationInput struct {
	RequestDate      string `json:"request_date" binding:"required"`
	RegType          string `json:"reg_type" binding:"required"`
	ProposedClockIn  string `json:"proposed_clock_in"`
	ProposedClockOut string `json:"proposed_clock_out"`
	Note             string `json:"note"`
}

type RegularizationRecord struct {
	ID               string  `json:"id"`
	EmployeeID       string  `json:"employee_id"`
	EmployeeName     string  `json:"employee_name,omitempty"`
	MyStep           string  `json:"my_step,omitempty"`
	RequestDate      string  `json:"request_date"`
	RegType          string  `json:"reg_type"`
	ProposedClockIn  *string `json:"proposed_clock_in,omitempty"`
	ProposedClockOut *string `json:"proposed_clock_out,omitempty"`
	Note             string  `json:"note"`
	RMStatus         string  `json:"rm_status"`
	RMActorID        *string `json:"rm_actor_id,omitempty"`
	RMActedAt        *string `json:"rm_acted_at,omitempty"`
	DLMStatus        string  `json:"dlm_status"`
	DLMActorID       *string `json:"dlm_actor_id,omitempty"`
	DLMActedAt       *string `json:"dlm_acted_at,omitempty"`
	OverallStatus    string  `json:"overall_status"`
	RejectionReason  *string `json:"rejection_reason,omitempty"`
	CreatedAt        string  `json:"created_at"`
}

type Handler struct {
	db *pgxpool.Pool
}

func NewHandler(db *pgxpool.Pool) *Handler {
	return &Handler{db: db}
}

func (h *Handler) RegisterRoutes(router gin.IRoutes) {
	router.GET("/attendance/logs", h.GetLogs)
	router.POST("/attendance/clock-in", h.ClockIn)
	router.POST("/attendance/clock-out", h.ClockOut)
	router.POST("/attendance/partial-day", h.CreatePartialDay)
	router.GET("/attendance/partial-day/team", h.ListTeamPartialDay)
	router.PATCH("/attendance/partial-day/:id/cancel", h.CancelPartialDay)
	router.PATCH("/attendance/partial-day/:id/:action", h.ReviewPartialDay)
	router.POST("/attendance/regularization", h.CreateRegularization)
	router.GET("/attendance/regularization/balance", h.RegularizationBalance)
	router.GET("/attendance/regularization/team", h.ListTeamRegularization)
	router.PATCH("/attendance/regularization/:id/:action", h.ReviewRegularization)
}

func (h *Handler) GetLogs(c *gin.Context) {
	actorID, ok := employeeIDFromClaims(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "Authentication required"})
		return
	}

	targetID, err := h.resolveEmployeeID(c.Request.Context(), c.Query("employeeId"), actorID)
	if err != nil {
		c.JSON(http.StatusOK, []LogRecord{})
		return
	}

	from := c.Query("from")
	to := c.Query("to")
	if from == "" {
		from = time.Now().AddDate(0, 0, -30).Format("2006-01-02")
	}
	if to == "" {
		to = time.Now().Format("2006-01-02")
	}

	rows, err := h.db.Query(c.Request.Context(), `
		SELECT id::text, employee_id::text, to_char(log_date, 'YYYY-MM-DD'),
		       clock_in, clock_out, total_hours, status, sessions
		FROM attendance_logs
		WHERE employee_id = $1 AND log_date BETWEEN $2::date AND $3::date
		ORDER BY log_date DESC`, targetID, from, to)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Unable to load attendance logs"})
		return
	}
	defer rows.Close()

	records := make([]LogRecord, 0)
	for rows.Next() {
		rec, err := scanLogRecord(rows)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"message": "Unable to parse attendance logs"})
			return
		}
		records = append(records, rec)
	}
	c.JSON(http.StatusOK, records)
}

func (h *Handler) ClockIn(c *gin.Context) {
	employeeID, ok := employeeIDFromClaims(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "Authentication required"})
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	_ = c.ShouldBindJSON(&body)
	mode := strings.ToUpper(strings.TrimSpace(body.Mode))
	if mode != "WFH" {
		mode = "PRESENT"
	}

	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	nowISO := now.Format(time.RFC3339)

	ctx := c.Request.Context()
	var existingSessions []byte
	var existingClockIn sql.NullTime
	err := h.db.QueryRow(ctx, `
		SELECT clock_in, sessions FROM attendance_logs WHERE employee_id = $1 AND log_date = $2::date`,
		employeeID, today,
	).Scan(&existingClockIn, &existingSessions)

	var sessions []Session
	if err == nil && len(existingSessions) > 0 {
		_ = json.Unmarshal(existingSessions, &sessions)
	}
	if len(sessions) > 0 && sessions[len(sessions)-1].ClockOut == nil {
		// Already clocked in; return current record.
		rec, err := h.getLogByDate(ctx, employeeID, today)
		if err == nil {
			c.JSON(http.StatusOK, rec)
			return
		}
	}

	sessions = append(sessions, Session{ClockIn: nowISO, ClockOut: nil})
	sessionsJSON, _ := json.Marshal(sessions)

	clockInTime := now
	if existingClockIn.Valid {
		clockInTime = existingClockIn.Time
	}

	_, err = h.db.Exec(ctx, `
		INSERT INTO attendance_logs (employee_id, log_date, clock_in, clock_out, total_hours, status, sessions)
		VALUES ($1, $2::date, $3, NULL, 0, $4, $5::jsonb)
		ON CONFLICT (employee_id, log_date) DO UPDATE SET
			clock_in = COALESCE(attendance_logs.clock_in, EXCLUDED.clock_in),
			clock_out = NULL,
			status = EXCLUDED.status,
			sessions = EXCLUDED.sessions,
			updated_at = NOW()`,
		employeeID, today, clockInTime, mode, string(sessionsJSON),
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Unable to clock in"})
		return
	}

	rec, err := h.getLogByDate(ctx, employeeID, today)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Unable to load updated attendance"})
		return
	}
	c.JSON(http.StatusOK, rec)
}

func (h *Handler) ClockOut(c *gin.Context) {
	employeeID, ok := employeeIDFromClaims(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "Authentication required"})
		return
	}

	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	nowISO := now.Format(time.RFC3339)

	ctx := c.Request.Context()
	var sessionsRaw []byte
	var status string
	err := h.db.QueryRow(ctx, `
		SELECT sessions, status FROM attendance_logs WHERE employee_id = $1 AND log_date = $2::date`,
		employeeID, today,
	).Scan(&sessionsRaw, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "You have not clocked in today."})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Unable to clock out"})
		return
	}

	var sessions []Session
	_ = json.Unmarshal(sessionsRaw, &sessions)
	if len(sessions) == 0 || sessions[len(sessions)-1].ClockOut != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "No active clock-in session found."})
		return
	}
	sessions[len(sessions)-1].ClockOut = &nowISO

	var totalHours float64
	for _, s := range sessions {
		start, err1 := time.Parse(time.RFC3339, s.ClockIn)
		if err1 != nil || s.ClockOut == nil {
			continue
		}
		end, err2 := time.Parse(time.RFC3339, *s.ClockOut)
		if err2 != nil {
			continue
		}
		if end.After(start) {
			totalHours += end.Sub(start).Hours()
		}
	}
	totalHours = math.Round(totalHours*100) / 100
	if totalHours > 0 && totalHours < 4 && status == "PRESENT" {
		status = "PARTIAL"
	}

	sessionsJSON, _ := json.Marshal(sessions)
	_, err = h.db.Exec(ctx, `
		UPDATE attendance_logs
		SET clock_out = $1, total_hours = $2, status = $3, sessions = $4::jsonb, updated_at = NOW()
		WHERE employee_id = $5 AND log_date = $6::date`,
		now, totalHours, status, string(sessionsJSON), employeeID, today,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Unable to clock out"})
		return
	}

	rec, err := h.getLogByDate(ctx, employeeID, today)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Unable to load updated attendance"})
		return
	}
	c.JSON(http.StatusOK, rec)
}

func (h *Handler) CreatePartialDay(c *gin.Context) {
	employeeID, ok := employeeIDFromClaims(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "Authentication required"})
		return
	}
	var req PartialDayInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid partial-day request"})
		return
	}

	var rec PartialDayRecord
	err := h.db.QueryRow(c.Request.Context(), `
		INSERT INTO attendance_partial_day_requests (employee_id, request_date, absence_type, start_time, end_time, reason, status)
		VALUES ($1, $2::date, $3, $4, $5, $6, 'PENDING')
		RETURNING id::text, employee_id::text, to_char(request_date, 'YYYY-MM-DD'), absence_type, start_time, end_time, reason, status, to_char(created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
		employeeID, req.RequestDate, req.AbsenceType, req.StartTime, req.EndTime, req.Reason,
	).Scan(&rec.ID, &rec.EmployeeID, &rec.RequestDate, &rec.AbsenceType, &rec.StartTime, &rec.EndTime, &rec.Reason, &rec.Status, &rec.CreatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not submit partial-day request"})
		return
	}
	c.JSON(http.StatusCreated, rec)
}

func (h *Handler) CancelPartialDay(c *gin.Context) {
	employeeID, ok := employeeIDFromClaims(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "Authentication required"})
		return
	}
	id := c.Param("id")
	var rec PartialDayRecord
	err := h.db.QueryRow(c.Request.Context(), `
		UPDATE attendance_partial_day_requests
		SET status = 'CANCELLED', updated_at = NOW()
		WHERE id = $1 AND employee_id = $2 AND status = 'PENDING'
		RETURNING id::text, employee_id::text, to_char(request_date, 'YYYY-MM-DD'), absence_type, start_time, end_time, reason, status, to_char(created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
		id, employeeID,
	).Scan(&rec.ID, &rec.EmployeeID, &rec.RequestDate, &rec.AbsenceType, &rec.StartTime, &rec.EndTime, &rec.Reason, &rec.Status, &rec.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"message": "Pending partial-day request not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not cancel request"})
		return
	}
	c.JSON(http.StatusOK, rec)
}

func (h *Handler) ListTeamPartialDay(c *gin.Context) {
	actorID, ok := employeeIDFromClaims(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "Authentication required"})
		return
	}
	rows, err := h.db.Query(c.Request.Context(), `
		SELECT p.id::text, p.employee_id::text, TRIM(COALESCE(e.first_name,'') || ' ' || COALESCE(e.last_name,'')) AS employee_name,
		       to_char(p.request_date, 'YYYY-MM-DD'), p.absence_type, p.start_time, p.end_time, p.reason, p.status,
		       p.reviewed_by::text, p.rejection_reason, to_char(p.reviewed_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		       to_char(p.created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		FROM attendance_partial_day_requests p
		JOIN employees e ON e.id = p.employee_id
		WHERE e.manager_id = $1 OR EXISTS (
			SELECT 1 FROM employees actor WHERE actor.id = $1 AND LOWER(actor.role) IN ('admin', 'hr manager', 'hr admin', 'hr')
		)
		ORDER BY p.created_at DESC`, actorID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not load team partial-day requests"})
		return
	}
	defer rows.Close()

	list := make([]PartialDayRecord, 0)
	for rows.Next() {
		var item PartialDayRecord
		var revBy, rejReason, revAt sql.NullString
		if err := rows.Scan(
			&item.ID, &item.EmployeeID, &item.EmployeeName, &item.RequestDate, &item.AbsenceType,
			&item.StartTime, &item.EndTime, &item.Reason, &item.Status,
			&revBy, &rejReason, &revAt, &item.CreatedAt,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not read partial-day requests"})
			return
		}
		if revBy.Valid {
			item.ReviewedBy = &revBy.String
		}
		if rejReason.Valid {
			item.RejectionReason = &rejReason.String
		}
		if revAt.Valid {
			item.ReviewedAt = &revAt.String
		}
		list = append(list, item)
	}
	c.JSON(http.StatusOK, list)
}

func (h *Handler) ReviewPartialDay(c *gin.Context) {
	actorID, ok := employeeIDFromClaims(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "Authentication required"})
		return
	}
	action := strings.ToLower(c.Param("action"))
	if action != "approve" && action != "reject" {
		c.JSON(http.StatusNotFound, gin.H{"message": "Route not found"})
		return
	}
	var body struct {
		RejectionReason string `json:"rejection_reason"`
	}
	_ = c.ShouldBindJSON(&body)
	status := "APPROVED"
	if action == "reject" {
		status = "REJECTED"
	}

	var item PartialDayRecord
	var revBy, rejReason, revAt sql.NullString
	err := h.db.QueryRow(c.Request.Context(), `
		UPDATE attendance_partial_day_requests
		SET status = $1, reviewed_by = $2, rejection_reason = NULLIF($3, ''), reviewed_at = NOW(), updated_at = NOW()
		WHERE id = $4 AND status = 'PENDING'
		RETURNING id::text, employee_id::text, to_char(request_date, 'YYYY-MM-DD'), absence_type, start_time, end_time, reason, status,
		          reviewed_by::text, rejection_reason, to_char(reviewed_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		          to_char(created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
		status, actorID, strings.TrimSpace(body.RejectionReason), c.Param("id"),
	).Scan(&item.ID, &item.EmployeeID, &item.RequestDate, &item.AbsenceType, &item.StartTime, &item.EndTime, &item.Reason, &item.Status, &revBy, &rejReason, &revAt, &item.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"message": "Pending partial-day request not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not update partial-day request"})
		return
	}
	if revBy.Valid {
		item.ReviewedBy = &revBy.String
	}
	if rejReason.Valid {
		item.RejectionReason = &rejReason.String
	}
	if revAt.Valid {
		item.ReviewedAt = &revAt.String
	}
	c.JSON(http.StatusOK, item)
}

func (h *Handler) CreateRegularization(c *gin.Context) {
	employeeID, ok := employeeIDFromClaims(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "Authentication required"})
		return
	}
	var req RegularizationInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid regularization request"})
		return
	}
	monthPrefix := req.RequestDate
	if len(monthPrefix) >= 7 {
		monthPrefix = monthPrefix[:7]
	}

	var used int
	_ = h.db.QueryRow(c.Request.Context(), `
		SELECT COUNT(*) FROM attendance_regularization_requests
		WHERE employee_id = $1 AND reg_type = $2 AND to_char(request_date, 'YYYY-MM') = $3 AND overall_status <> 'REJECTED'`,
		employeeID, req.RegType, monthPrefix,
	).Scan(&used)
	if used >= 2 {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"message": "Monthly regularization quota (2 per type) exceeded."})
		return
	}

	dlmStatus := "NOT_REQUIRED"
	if req.RegType == "TYPE_B" {
		dlmStatus = "PENDING"
	}

	var rec RegularizationRecord
	var propIn, propOut sql.NullString
	err := h.db.QueryRow(c.Request.Context(), `
		INSERT INTO attendance_regularization_requests (
			employee_id, request_date, reg_type, proposed_clock_in, proposed_clock_out, note,
			rm_status, dlm_status, overall_status
		) VALUES ($1, $2::date, $3, NULLIF($4, ''), NULLIF($5, ''), $6, 'PENDING', $7, 'PENDING_RM')
		RETURNING id::text, employee_id::text, to_char(request_date, 'YYYY-MM-DD'), reg_type,
		          proposed_clock_in, proposed_clock_out, note, rm_status, dlm_status, overall_status,
		          to_char(created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
		employeeID, req.RequestDate, req.RegType, req.ProposedClockIn, req.ProposedClockOut, req.Note, dlmStatus,
	).Scan(&rec.ID, &rec.EmployeeID, &rec.RequestDate, &rec.RegType, &propIn, &propOut, &rec.Note, &rec.RMStatus, &rec.DLMStatus, &rec.OverallStatus, &rec.CreatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not submit regularization request"})
		return
	}
	if propIn.Valid {
		rec.ProposedClockIn = &propIn.String
	}
	if propOut.Valid {
		rec.ProposedClockOut = &propOut.String
	}
	c.JSON(http.StatusCreated, rec)
}

func (h *Handler) RegularizationBalance(c *gin.Context) {
	actorID, ok := employeeIDFromClaims(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "Authentication required"})
		return
	}
	targetID, err := h.resolveEmployeeID(c.Request.Context(), c.Query("employeeId"), actorID)
	if err != nil {
		targetID = actorID
	}
	month := c.Query("month")
	if month == "" {
		month = time.Now().Format("2006-01")
	}

	var usedA, usedB int
	rows, err := h.db.Query(c.Request.Context(), `
		SELECT reg_type, COUNT(*) FROM attendance_regularization_requests
		WHERE employee_id = $1 AND to_char(request_date, 'YYYY-MM') = $2 AND overall_status <> 'REJECTED'
		GROUP BY reg_type`, targetID, month)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var t string
			var cnt int
			if rows.Scan(&t, &cnt) == nil {
				if t == "TYPE_A" {
					usedA = cnt
				} else if t == "TYPE_B" {
					usedB = cnt
				}
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"month":  month,
		"quota":  2,
		"TYPE_A": gin.H{"used": usedA},
		"TYPE_B": gin.H{"used": usedB},
	})
}

func (h *Handler) ListTeamRegularization(c *gin.Context) {
	actorID, ok := employeeIDFromClaims(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "Authentication required"})
		return
	}
	rows, err := h.db.Query(c.Request.Context(), `
		SELECT r.id::text, r.employee_id::text, TRIM(COALESCE(e.first_name,'') || ' ' || COALESCE(e.last_name,'')) AS employee_name,
		       to_char(r.request_date, 'YYYY-MM-DD'), r.reg_type, r.proposed_clock_in, r.proposed_clock_out,
		       r.note, r.rm_status, r.dlm_status, r.overall_status, r.rejection_reason,
		       to_char(r.created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
		FROM attendance_regularization_requests r
		JOIN employees e ON e.id = r.employee_id
		WHERE e.manager_id = $1 OR EXISTS (
			SELECT 1 FROM employees actor WHERE actor.id = $1 AND LOWER(actor.role) IN ('admin', 'hr manager', 'hr admin', 'hr')
		)
		ORDER BY r.created_at DESC`, actorID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not load team regularization requests"})
		return
	}
	defer rows.Close()

	list := make([]RegularizationRecord, 0)
	for rows.Next() {
		var item RegularizationRecord
		var propIn, propOut, rejReason sql.NullString
		if err := rows.Scan(
			&item.ID, &item.EmployeeID, &item.EmployeeName, &item.RequestDate, &item.RegType,
			&propIn, &propOut, &item.Note, &item.RMStatus, &item.DLMStatus, &item.OverallStatus,
			&rejReason, &item.CreatedAt,
		); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not read regularization requests"})
			return
		}
		item.MyStep = "RM"
		if item.OverallStatus == "PENDING_DLM" {
			item.MyStep = "DLM"
		}
		if propIn.Valid {
			item.ProposedClockIn = &propIn.String
		}
		if propOut.Valid {
			item.ProposedClockOut = &propOut.String
		}
		if rejReason.Valid {
			item.RejectionReason = &rejReason.String
		}
		list = append(list, item)
	}
	c.JSON(http.StatusOK, list)
}

func (h *Handler) ReviewRegularization(c *gin.Context) {
	actorID, ok := employeeIDFromClaims(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "Authentication required"})
		return
	}
	action := strings.ToLower(c.Param("action"))
	if action != "approve" && action != "reject" {
		c.JSON(http.StatusNotFound, gin.H{"message": "Route not found"})
		return
	}
	var body struct {
		RejectionReason string `json:"rejection_reason"`
	}
	_ = c.ShouldBindJSON(&body)

	var currentOverall, dlmStatus string
	err := h.db.QueryRow(c.Request.Context(), `SELECT overall_status, dlm_status FROM attendance_regularization_requests WHERE id = $1`, c.Param("id")).Scan(&currentOverall, &dlmStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusNotFound, gin.H{"message": "Regularization request not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Unable to process request"})
		return
	}

	nextOverall := "APPROVED"
	nextRM := "APPROVED"
	nextDLM := dlmStatus
	if action == "reject" {
		nextOverall = "REJECTED"
		if currentOverall == "PENDING_RM" {
			nextRM = "REJECTED"
		} else {
			nextDLM = "REJECTED"
		}
	} else if currentOverall == "PENDING_RM" && dlmStatus == "PENDING" {
		nextOverall = "PENDING_DLM"
	} else {
		if currentOverall == "PENDING_DLM" {
			nextDLM = "APPROVED"
		}
	}

	var item RegularizationRecord
	var propIn, propOut, rejReason sql.NullString
	err = h.db.QueryRow(c.Request.Context(), `
		UPDATE attendance_regularization_requests
		SET rm_status = $1, rm_actor_id = COALESCE(rm_actor_id, $2), rm_acted_at = COALESCE(rm_acted_at, NOW()),
		    dlm_status = $3, overall_status = $4, rejection_reason = NULLIF($5, ''), updated_at = NOW()
		WHERE id = $6
		RETURNING id::text, employee_id::text, to_char(request_date, 'YYYY-MM-DD'), reg_type,
		          proposed_clock_in, proposed_clock_out, note, rm_status, dlm_status, overall_status,
		          rejection_reason, to_char(created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
		nextRM, actorID, nextDLM, nextOverall, strings.TrimSpace(body.RejectionReason), c.Param("id"),
	).Scan(&item.ID, &item.EmployeeID, &item.RequestDate, &item.RegType, &propIn, &propOut, &item.Note, &item.RMStatus, &item.DLMStatus, &item.OverallStatus, &rejReason, &item.CreatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not update regularization request"})
		return
	}
	if propIn.Valid {
		item.ProposedClockIn = &propIn.String
	}
	if propOut.Valid {
		item.ProposedClockOut = &propOut.String
	}
	if rejReason.Valid {
		item.RejectionReason = &rejReason.String
	}
	c.JSON(http.StatusOK, item)
}

func (h *Handler) getLogByDate(ctx context.Context, employeeID, logDate string) (LogRecord, error) {
	row := h.db.QueryRow(ctx, `
		SELECT id::text, employee_id::text, to_char(log_date, 'YYYY-MM-DD'),
		       clock_in, clock_out, total_hours, status, sessions
		FROM attendance_logs
		WHERE employee_id = $1 AND log_date = $2::date`, employeeID, logDate)
	return scanLogRecord(row)
}

func scanLogRecord(scanner interface{ Scan(dest ...any) error }) (LogRecord, error) {
	var rec LogRecord
	var clockIn, clockOut sql.NullTime
	var sessionsRaw []byte
	if err := scanner.Scan(&rec.ID, &rec.EmployeeID, &rec.LogDate, &clockIn, &clockOut, &rec.TotalHours, &rec.Status, &sessionsRaw); err != nil {
		return LogRecord{}, err
	}
	if clockIn.Valid {
		s := clockIn.Time.UTC().Format(time.RFC3339)
		rec.ClockIn = &s
	}
	if clockOut.Valid {
		s := clockOut.Time.UTC().Format(time.RFC3339)
		rec.ClockOut = &s
	}
	rec.Sessions = []Session{}
	if len(sessionsRaw) > 0 {
		_ = json.Unmarshal(sessionsRaw, &rec.Sessions)
	}
	return rec, nil
}

func (h *Handler) resolveEmployeeID(ctx context.Context, rawID, fallbackUUID string) (string, error) {
	rawID = strings.TrimSpace(rawID)
	if rawID == "" {
		return fallbackUUID, nil
	}
	var resolved string
	err := h.db.QueryRow(ctx, `SELECT id::text FROM employees WHERE id::text = $1 OR employee_code = $1 LIMIT 1`, rawID).Scan(&resolved)
	if err != nil {
		return "", err
	}
	return resolved, nil
}

func employeeIDFromClaims(c *gin.Context) (string, bool) {
	value, ok := c.Get("claims")
	if !ok {
		return "", false
	}
	if m, ok := value.(map[string]any); ok {
		id, _ := m["employee_id"].(string)
		return id, id != ""
	}
	return "", false
}
