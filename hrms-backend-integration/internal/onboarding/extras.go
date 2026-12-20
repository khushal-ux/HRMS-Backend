package onboarding

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

type AdminEmployeeDTO struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Department         string   `json:"department"`
	DateOfJoining      string   `json:"date_of_joining"`
	DaysSinceJoining   int      `json:"days_since_joining"`
	CompletionPct      int      `json:"completion_pct"`
	IncompleteSections []string `json:"incomplete_sections"`
}

func (h *Handler) RegisterExtraRoutes(router gin.IRoutes) {
	router.GET("/onboarding/completion", h.GetCompletion)
	router.GET("/onboarding/admin/employees", h.AdminEmployees)
	router.GET("/approvals/documents", h.PendingDocumentApprovals)
	router.POST("/approvals/documents/:id/:decision", h.DecideDocumentApproval)
}

func (h *Handler) AdminEmployees(c *gin.Context) {
	if !requireOnboardingAdmin(c) {
		return
	}
	dashboard, err := h.GetAdminDashboard(c.Request.Context(), 1, 100, nil)
	if err != nil {
		fail(c)
		return
	}

	deptMap := make(map[string]struct{ Dept, Joining string })
	rows, err := h.db.Query(c.Request.Context(), `SELECT id::text, COALESCE(department, ''), to_char(COALESCE(joining_date, created_at::date), 'YYYY-MM-DD') FROM employees`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var id, dept, joining string
			if rows.Scan(&id, &dept, &joining) == nil {
				deptMap[id] = struct{ Dept, Joining string }{dept, joining}
			}
		}
	}

	result := make([]AdminEmployeeDTO, 0, len(dashboard.Employees))
	for _, row := range dashboard.Employees {
		meta := deptMap[row.EmployeeID]
		incomplete := row.IncompleteSections
		if incomplete == nil {
			incomplete = []string{}
		}
		result = append(result, AdminEmployeeDTO{
			ID:                 row.EmployeeID,
			Name:               row.Name,
			Department:         meta.Dept,
			DateOfJoining:      meta.Joining,
			DaysSinceJoining:   row.DaysSinceJoining,
			CompletionPct:      row.CompletionPct,
			IncompleteSections: incomplete,
		})
	}
	c.JSON(http.StatusOK, result)
}

func (h *Handler) PendingDocumentApprovals(c *gin.Context) {
	if !requireOnboardingAdmin(c) {
		return
	}
	rows, err := h.db.Query(c.Request.Context(), `
		SELECT d.id::text, d.file_name, d.document_type, d.verification_status,
		       COALESCE(e.employee_code, d.employee_id::text),
		       TRIM(COALESCE(e.first_name,'') || ' ' || COALESCE(e.last_name,'')),
		       to_char(d.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
		       COALESCE(d.s3_url, '')
		FROM employee_documents d
		JOIN employees e ON e.id = d.employee_id
		WHERE d.verification_status = 'PENDING'
		ORDER BY d.created_at DESC`)
	if err != nil {
		fail(c)
		return
	}
	defer rows.Close()

	type pendingDoc struct {
		ID                 string `json:"id"`
		FileName           string `json:"file_name"`
		Category           string `json:"category"`
		VerificationStatus string `json:"verification_status"`
		EmployeeID         string `json:"employeeId"`
		EmployeeName       string `json:"employeeName"`
		UploadedAt         string `json:"uploadedAt"`
		FileURL            string `json:"file_url,omitempty"`
		// snake_case aliases used by the HR Document Verification page
		EmployeeNameSnake string `json:"employee_name"`
		DocCategory       string `json:"doc_category"`
		UploadedAtSnake   string `json:"uploaded_at"`
	}
	items := make([]pendingDoc, 0)
	for rows.Next() {
		var item pendingDoc
		if err := rows.Scan(&item.ID, &item.FileName, &item.Category, &item.VerificationStatus, &item.EmployeeID, &item.EmployeeName, &item.UploadedAt, &item.FileURL); err != nil {
			fail(c)
			return
		}
		item.EmployeeNameSnake, item.DocCategory, item.UploadedAtSnake = item.EmployeeName, item.Category, item.UploadedAt
		items = append(items, item)
	}
	c.JSON(http.StatusOK, items)
}

func (h *Handler) DecideDocumentApproval(c *gin.Context) {
	if !requireOnboardingAdmin(c) {
		return
	}
	claimsID, _ := employeeClaim(c)
	decision := strings.ToLower(c.Param("decision"))
	if decision != "approve" && decision != "reject" {
		c.JSON(http.StatusNotFound, gin.H{"message": "Route not found"})
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	_ = c.ShouldBindJSON(&body)

	status := "VERIFIED"
	if decision == "reject" {
		status = "REJECTED"
	}
	tag, err := h.db.Exec(c.Request.Context(), `
		UPDATE employee_documents
		SET verification_status = $1, verified_by = $2, verified_at = NOW(), rejection_note = NULLIF($3, ''), updated_at = NOW()
		WHERE id = $4`,
		status, claimsID, strings.TrimSpace(body.Reason), c.Param("id"),
	)
	if err != nil {
		fail(c)
		return
	}
	if tag.RowsAffected() == 0 {
		notFound(c)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": c.Param("id"), "verification_status": status})
}
