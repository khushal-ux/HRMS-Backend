package onboarding

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// getIncompleteSections returns the names of sections
// that are not completed.
func getIncompleteSections(steps map[string]bool) []string {
	sectionNames := map[string]string{
		"primary":    "Primary Info",
		"contact":    "Contact",
		"identity":   "Identity",
		"addresses":  "Address",
		"relations":  "Relations",
		"education":  "Education",
		"experience": "Experience",
		"documents":  "Documents",
		"assets":     "Assets",
	}

	order := []string{
		"primary",
		"contact",
		"identity",
		"addresses",
		"relations",
		"education",
		"experience",
		"documents",
		"assets",
	}

	var incomplete []string

	for _, section := range order {
		if !steps[section] {
			incomplete = append(incomplete, sectionNames[section])
		}
	}

	return incomplete
}

// buildDashboardRow combines employee information
// and completion data into one dashboard row.
func buildDashboardRow(
	emp DashboardEmployee,
	completion CompletionDTO,
) DashboardRowDTO {

	fullName := strings.TrimSpace(
		emp.FirstName + " " + emp.LastName,
	)

	daysSinceJoining := int(
		time.Since(emp.JoiningDate).Hours() / 24,
	)

	return DashboardRowDTO{
		EmployeeID:         emp.EmployeeID,
		Name:               fullName,
		DaysSinceJoining:   daysSinceJoining,
		CompletionPct:      completion.Percentage,
		IncompleteSections: getIncompleteSections(completion.Steps),
	}
}

// GetAdminDashboard fetches employees and their onboarding
// completion information for the admin dashboard.

func (h *Handler) GetAdminDashboard(
	ctx context.Context,
	page int,
	limit int,
	completionBelow *int,
) (AdminDashboardDTO, error) {

	if page < 1 {
		return AdminDashboardDTO{}, errors.New("page must be greater than zero")
	}

	if limit < 1 {
		return AdminDashboardDTO{}, errors.New("limit must be greater than zero")
	}

	if completionBelow != nil &&
		(*completionBelow < 0 || *completionBelow > 100) {
		return AdminDashboardDTO{}, errors.New("completionBelow must be between 0 and 100")
	}

	// Fetch all employees because filtering must happen
	// before pagination.
	employees, err := h.repo.GetDashboardEmployees(
		ctx,
		0,
		0,
	)
	if err != nil {
		return AdminDashboardDTO{}, err
	}

	var filteredRows []DashboardRowDTO

	// Calculate completion for every employee.
	for _, emp := range employees {
		completion, err := h.repo.GetCompletion(
			ctx,
			emp.EmployeeID,
		)
		if err != nil {
			return AdminDashboardDTO{}, err
		}

		row := buildDashboardRow(emp, completion)

		// Apply completion filter.
		if completionBelow != nil &&
			row.CompletionPct >= *completionBelow {
			continue
		}

		filteredRows = append(filteredRows, row)
	}

	// Total matching employees before pagination.
	total := len(filteredRows)

	// Apply pagination.
	offset := (page - 1) * limit

	if offset >= total {
		filteredRows = []DashboardRowDTO{}
	} else {
		end := offset + limit

		if end > total {
			end = total
		}

		filteredRows = filteredRows[offset:end]
	}

	return AdminDashboardDTO{
		Employees: filteredRows,
		Total:     total,
		Page:      page,
		Limit:     limit,
	}, nil
}

func (h *Handler) AdminDashboard(c *gin.Context) {
	if !requireOnboardingAdmin(c) {
		return
	}

	// Read page.
	page := 1
	if value := c.Query("page"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Invalid page",
			})
			return
		}
		page = parsed
	}

	// Read limit.
	limit := 10
	if value := c.Query("limit"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Invalid limit",
			})
			return
		}
		limit = parsed
	}

	// Read optional completionBelow filter.
	var completionBelow *int

	if value := c.Query("completionBelow"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Invalid completionBelow value",
			})
			return
		}

		completionBelow = &parsed
	}

	// Call dashboard logic.
	result, err := h.GetAdminDashboard(
		c.Request.Context(),
		page,
		limit,
		completionBelow,
	)

	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, result)
}
