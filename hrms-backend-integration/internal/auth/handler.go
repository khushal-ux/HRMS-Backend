package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/wil/hrms/pkg/middleware"
)

type PublicUser struct {
	ID                 string  `json:"id"`
	EmployeeID         string  `json:"employeeId"`
	FirstName          string  `json:"firstName"`
	LastName           string  `json:"lastName"`
	Email              string  `json:"email"`
	Phone              string  `json:"phone,omitempty"`
	Role               string  `json:"role"`
	Department         string  `json:"department"`
	Designation        string  `json:"designation"`
	EmploymentType     string  `json:"employmentType"`
	JoiningDate        string  `json:"joiningDate"`
	ManagerID          *string `json:"managerId"`
	ReportingManagerID *string `json:"reportingManagerId"`
	Location           string  `json:"location"`
	Status             string  `json:"status"`
}

type loginRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required"`
}

type registerRequest struct {
	FirstName   string `json:"firstName" binding:"required"`
	LastName    string `json:"lastName" binding:"required"`
	Email       string `json:"email" binding:"required,email"`
	Password    string `json:"password" binding:"required,min=6"`
	Department  string `json:"department" binding:"required"`
	Designation string `json:"designation" binding:"required"`
}

type updateManagerRequest struct {
	ReportingManagerID string `json:"reportingManagerId" binding:"required"`
}

type Handler struct {
	db        *pgxpool.Pool
	jwtSecret []byte
}

func NewHandler(db *pgxpool.Pool, jwtSecret []byte) *Handler {
	return &Handler{db: db, jwtSecret: append([]byte(nil), jwtSecret...)}
}

func (h *Handler) RegisterRoutes(router gin.IRoutes) {
	router.POST("/auth/login", h.Login)
	router.POST("/auth/register", h.Register)
	router.GET("/auth/me", h.Me)
	router.GET("/employees", h.ListEmployees)
	router.PATCH("/employees/:id/manager", h.UpdateManager)
}

func (h *Handler) Login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Valid email and password are required."})
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	user, passwordHash, err := h.findByEmail(c.Request.Context(), email)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusUnauthorized, gin.H{"message": "Email or password is incorrect."})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Unable to sign in right now."})
		return
	}

	if !verifyPassword(passwordHash, req.Password) {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "Email or password is incorrect."})
		return
	}
	if !strings.EqualFold(user.Status, "Active") && !strings.EqualFold(user.Status, "On Leave") {
		c.JSON(http.StatusForbidden, gin.H{"message": "This employee account is inactive. Please contact HR."})
		return
	}

	token, err := middleware.SignToken(h.jwtSecret, middleware.TokenClaims{
		EmployeeID:   user.ID,
		EmployeeCode: user.EmployeeID,
		Email:        user.Email,
		Role:         user.Role,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not issue session token."})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"token": token,
		"user":  user,
	})
}

func (h *Handler) Register(c *gin.Context) {
	var req registerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Please provide all required registration fields (password min 6 chars)."})
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	if _, _, err := h.findByEmail(c.Request.Context(), email); err == nil {
		c.JSON(http.StatusConflict, gin.H{"message": "An account with this email already exists."})
		return
	} else if !errors.Is(err, pgx.ErrNoRows) {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not verify email uniqueness."})
		return
	}

	hashed, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not secure password."})
		return
	}

	ctx := c.Request.Context()
	tx, err := h.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not start registration."})
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()

	nextCode, err := nextEmployeeCode(ctx, tx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not allocate employee code."})
		return
	}

	var defaultManagerID sql.NullString
	_ = tx.QueryRow(ctx, `SELECT id::text FROM employees WHERE LOWER(role) = 'manager' AND status = 'Active' ORDER BY employee_code NULLS LAST, created_at LIMIT 1`).Scan(&defaultManagerID)

	newID := uuid.NewString()
	today := time.Now().Format("2006-01-02")

	var mgrParam any
	if defaultManagerID.Valid {
		mgrParam = defaultManagerID.String
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO employees (
			id, employee_code, first_name, last_name, email, personal_email,
			password_hash, role, employment_context_role, department, designation,
			employment_type, joining_date, manager_id, location, status
		) VALUES ($1,$2,$3,$4,$5,$5,$6,'Employee','EMPLOYEE',$7,$8,'Full-time',$9,$10,'India','Active')`,
		newID, nextCode, strings.TrimSpace(req.FirstName), strings.TrimSpace(req.LastName),
		email, string(hashed), strings.TrimSpace(req.Department), strings.TrimSpace(req.Designation),
		today, mgrParam,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not create employee account."})
		return
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO leave_balances (employee_id, leave_type_id, year, allocated, carry_forward, used, pending)
		SELECT $1, lt.id, y.yr, lt.annual_allowance, 0, 0, 0
		FROM leave_types lt
		CROSS JOIN (SELECT DISTINCT unnest(ARRAY[2026, EXTRACT(YEAR FROM NOW())::int]) AS yr) y
		WHERE lt.active = true
		ON CONFLICT (employee_id, leave_type_id, year) DO NOTHING`,
		newID,
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not initialize leave balances."})
		return
	}

	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not complete registration."})
		return
	}

	var mgrPtr *string
	if defaultManagerID.Valid {
		val := defaultManagerID.String
		mgrPtr = &val
	}

	user := PublicUser{
		ID:                 newID,
		EmployeeID:         nextCode,
		FirstName:          strings.TrimSpace(req.FirstName),
		LastName:           strings.TrimSpace(req.LastName),
		Email:              email,
		Role:               "Employee",
		Department:         strings.TrimSpace(req.Department),
		Designation:        strings.TrimSpace(req.Designation),
		EmploymentType:     "Full-time",
		JoiningDate:        today,
		ManagerID:          mgrPtr,
		ReportingManagerID: mgrPtr,
		Location:           "India",
		Status:             "Active",
	}

	c.JSON(http.StatusCreated, gin.H{
		"message": "Account created. Please log in to continue.",
		"user":    user,
	})
}

func (h *Handler) Me(c *gin.Context) {
	employeeID, ok := employeeIDFromClaims(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "Authentication required."})
		return
	}
	user, err := h.findByID(c.Request.Context(), employeeID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"message": "Employee not found."})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not load user profile."})
		return
	}
	c.JSON(http.StatusOK, user)
}

func (h *Handler) ListEmployees(c *gin.Context) {
	if _, ok := employeeIDFromClaims(c); !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "Authentication required."})
		return
	}
	rows, err := h.db.Query(c.Request.Context(), `
		SELECT
			id::text,
			COALESCE(employee_code, id::text),
			COALESCE(first_name, ''),
			COALESCE(last_name, ''),
			COALESCE(email, COALESCE(personal_email, '')),
			COALESCE(mobile_no, ''),
			COALESCE(role, 'Employee'),
			COALESCE(department, 'Engineering'),
			COALESCE(designation, 'Employee'),
			COALESCE(employment_type, 'Full-time'),
			to_char(COALESCE(joining_date, created_at::date), 'YYYY-MM-DD'),
			manager_id::text,
			COALESCE(location, 'India'),
			COALESCE(status, 'Active')
		FROM employees
		ORDER BY employee_code NULLS LAST, created_at ASC`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not load employee directory."})
		return
	}
	defer rows.Close()

	users := make([]PublicUser, 0)
	for rows.Next() {
		u, err := scanPublicUser(rows)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not read employee directory."})
			return
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not load employee directory."})
		return
	}
	c.JSON(http.StatusOK, users)
}

func (h *Handler) UpdateManager(c *gin.Context) {
	actorID, ok := employeeIDFromClaims(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"message": "Authentication required."})
		return
	}
	actor, err := h.findByID(c.Request.Context(), actorID)
	if err != nil || !strings.EqualFold(actor.Role, "Admin") {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"message": "Only Admin users can change reporting relationships."})
		return
	}

	targetID := c.Param("id")
	var req updateManagerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "reportingManagerId is required."})
		return
	}

	if targetID == req.ReportingManagerID {
		c.JSON(http.StatusBadRequest, gin.H{"message": "A user cannot report to themselves."})
		return
	}

	target, err := h.findByID(c.Request.Context(), targetID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "User not found."})
		return
	}
	manager, err := h.findByID(c.Request.Context(), req.ReportingManagerID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Select an existing active manager."})
		return
	}
	if !strings.EqualFold(manager.Role, "Manager") || !strings.EqualFold(manager.Status, "Active") {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Select an existing active manager."})
		return
	}
	if strings.EqualFold(target.Role, "Admin") {
		c.JSON(http.StatusBadRequest, gin.H{"message": "The Admin account does not require a reporting manager."})
		return
	}

	tag, err := h.db.Exec(c.Request.Context(), `UPDATE employees SET manager_id = $1, updated_at = NOW() WHERE id = $2`, manager.ID, target.ID)
	if err != nil || tag.RowsAffected() == 0 {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "Could not update reporting manager."})
		return
	}

	target.ManagerID = &manager.ID
	target.ReportingManagerID = &manager.ID
	c.JSON(http.StatusOK, target)
}

func (h *Handler) findByEmail(ctx context.Context, email string) (PublicUser, string, error) {
	row := h.db.QueryRow(ctx, `
		SELECT
			id::text,
			COALESCE(employee_code, id::text),
			COALESCE(first_name, ''),
			COALESCE(last_name, ''),
			COALESCE(email, COALESCE(personal_email, '')),
			COALESCE(mobile_no, ''),
			COALESCE(role, 'Employee'),
			COALESCE(department, 'Engineering'),
			COALESCE(designation, 'Employee'),
			COALESCE(employment_type, 'Full-time'),
			to_char(COALESCE(joining_date, created_at::date), 'YYYY-MM-DD'),
			manager_id::text,
			COALESCE(location, 'India'),
			COALESCE(status, 'Active'),
			COALESCE(password_hash, '')
		FROM employees
		WHERE LOWER(email) = $1
		LIMIT 1`, email)

	var u PublicUser
	var phone sql.NullString
	var managerID sql.NullString
	var passwordHash string
	if err := row.Scan(
		&u.ID, &u.EmployeeID, &u.FirstName, &u.LastName, &u.Email,
		&phone, &u.Role, &u.Department, &u.Designation, &u.EmploymentType,
		&u.JoiningDate, &managerID, &u.Location, &u.Status, &passwordHash,
	); err != nil {
		return PublicUser{}, "", err
	}
	u.Phone = phone.String
	if managerID.Valid {
		v := managerID.String
		u.ManagerID = &v
		u.ReportingManagerID = &v
	}
	return u, passwordHash, nil
}

func (h *Handler) findByID(ctx context.Context, id string) (PublicUser, error) {
	row := h.db.QueryRow(ctx, `
		SELECT
			id::text,
			COALESCE(employee_code, id::text),
			COALESCE(first_name, ''),
			COALESCE(last_name, ''),
			COALESCE(email, COALESCE(personal_email, '')),
			COALESCE(mobile_no, ''),
			COALESCE(role, 'Employee'),
			COALESCE(department, 'Engineering'),
			COALESCE(designation, 'Employee'),
			COALESCE(employment_type, 'Full-time'),
			to_char(COALESCE(joining_date, created_at::date), 'YYYY-MM-DD'),
			manager_id::text,
			COALESCE(location, 'India'),
			COALESCE(status, 'Active')
		FROM employees
		WHERE id = $1
		LIMIT 1`, id)

	return scanPublicUser(row)
}

func scanPublicUser(scanner interface{ Scan(dest ...any) error }) (PublicUser, error) {
	var u PublicUser
	var phone sql.NullString
	var managerID sql.NullString
	if err := scanner.Scan(
		&u.ID, &u.EmployeeID, &u.FirstName, &u.LastName, &u.Email,
		&phone, &u.Role, &u.Department, &u.Designation, &u.EmploymentType,
		&u.JoiningDate, &managerID, &u.Location, &u.Status,
	); err != nil {
		return PublicUser{}, err
	}
	u.Phone = phone.String
	if managerID.Valid {
		v := managerID.String
		u.ManagerID = &v
		u.ReportingManagerID = &v
	}
	return u, nil
}

func nextEmployeeCode(ctx context.Context, tx pgx.Tx) (string, error) {
	rows, err := tx.Query(ctx, `SELECT employee_code FROM employees WHERE employee_code LIKE 'EMP-%'`)
	if err != nil {
		return "", err
	}
	defer rows.Close()

	maxNum := 1000
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return "", err
		}
		trimmed := strings.TrimPrefix(code, "EMP-")
		if n, err := strconv.Atoi(trimmed); err == nil && n > maxNum {
			maxNum = n
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return fmt.Sprintf("EMP-%d", maxNum+1), nil
}

func verifyPassword(hash, password string) bool {
	if hash == "" || password == "" {
		return false
	}
	if strings.HasPrefix(hash, "$2y$") {
		hash = "$2a$" + hash[4:]
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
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
