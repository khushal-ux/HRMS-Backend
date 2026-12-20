package onboarding

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"net/http"
	"net/mail"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wil/hrms/pkg/middleware"
	"github.com/wil/hrms/pkg/utils"
)

// Handler serves onboarding profile and identity endpoints.
type ReminderDispatcher interface {
	Dispatch(context.Context, string, string) error
}

// Handler contains the database, encryption, validation, and notification dependencies used by onboarding endpoints.
type Handler struct {
	db              *pgxpool.Pool
	aesKey          []byte
	notifications   ReminderDispatcher
	profileService  *ProfileService
	documentService *DocumentService
	validator       *validator.Validate
	ownerFn         func(context.Context, string) (string, error)
	storage         DocumentStorage
	repo            *Repository
}

func (h *Handler) SetStorageService(storage DocumentStorage) {
	h.storage = storage
}

// NewHandler initializes an onboarding handler and optionally attaches a reminder dispatcher.
func NewHandler(db *pgxpool.Pool, aesKey []byte, dispatcher ...ReminderDispatcher) *Handler {
	repository := NewRepository(db)

	h := &Handler{
		db:              db,
		repo:            repository, // Added this
		aesKey:          append([]byte(nil), aesKey...),
		profileService:  NewProfileService(repository, aesKey),
		documentService: NewDocumentService(db, nil),
		validator:       validator.New(),
		ownerFn:         repository.HRAdminOwner,
	}

	if len(dispatcher) > 0 {
		h.notifications = dispatcher[0]
	}

	return h
}

// NewHandlerWithStorage initializes onboarding with document object storage.
func NewHandlerWithStorage(
	db *pgxpool.Pool,
	aesKey []byte,
	dispatcher ReminderDispatcher,
	storage DocumentStorage,
) *Handler {
	h := NewHandler(db, aesKey, dispatcher)

	h.storage = storage
	h.documentService = NewDocumentService(db, storage)

	return h
}

// ContactRequest contains the employee contact fields accepted by the public contact endpoint.
type ContactRequest struct {
	EmployeeID    string `json:"employee_id"`
	PersonalEmail string `json:"personal_email" binding:"required,email,max=255"`
	MobileNo      string `json:"mobile_no" binding:"required,e164"`
	WorkNo        string `json:"work_no" binding:"omitempty,e164"`
}

// IdentityRequest identifies an employee identity document and its value.
type IdentityRequest struct {
	EmployeeID string `json:"employee_id"`
	DocType    string `json:"doc_type" binding:"required,oneof=AADHAAR PAN PASSPORT"`
	DocNumber  string `json:"doc_number" binding:"required"`
}

// Validation patterns restrict identifiers, phone numbers, identity documents, and postal codes.
var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
var phonePattern = regexp.MustCompile(`^[0-9+() .-]{7,20}$`)
var aadhaarPattern = regexp.MustCompile(`^[0-9]{12}$`)
var panPattern = regexp.MustCompile(`^[A-Za-z]{5}[0-9]{4}[A-Za-z]$`)
var postalCodePattern = regexp.MustCompile(`^[0-9]{6}$`)
var relationPhonePattern = regexp.MustCompile(`^[6-9][0-9]{9}$`)

// StandardResponse is the common response envelope used by profile and update endpoints.
type StandardResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

// employeeClaim reads the authenticated employee ID from the supported claims formats.
func employeeClaim(c *gin.Context) (string, bool) {
	value, ok := c.Get("claims")
	if !ok {
		return "", false
	}
	switch claim := value.(type) {
	case Claims:
		return claim.EmployeeID, claim.EmployeeID != ""
	case *Claims:
		if claim != nil {
			return claim.EmployeeID, claim.EmployeeID != ""
		}
	case map[string]any:
		id, _ := claim["employee_id"].(string)
		if id == "" {
			id, _ = claim["EmployeeID"].(string)
		}
		return id, id != ""
	case map[string]string:
		id := claim["employee_id"]
		if id == "" {
			id = claim["EmployeeID"]
		}
		return id, id != ""
	}
	return "", false
}

// GetProfile returns the complete onboarding profile for the authenticated employee.
func (h *Handler) GetProfile(c *gin.Context) {
	employeeID, ok := employeeClaim(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, StandardResponse{Code: 40101, Message: "Authentication claims are required"})
		return
	}
	profile, err := h.profileService.GetFullProfile(c.Request.Context(), employeeID)
	if err != nil {
		fail(c)
		return
	}
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: profile})
}

// UpdatePrimary validates and saves the authenticated employee's primary details.
func (h *Handler) UpdatePrimary(c *gin.Context) {
	employeeID, ok := employeeClaim(c)
	if !ok {
		unauthorized(c)
		return
	}
	var req PrimaryDetailsRequest
	if c.ShouldBindJSON(&req) != nil || h.validator.Struct(req) != nil {
		reject(c, "Primary details are invalid")
		return
	}
	dob, err := time.Parse("2006-01-02", req.DOB)
	if err != nil || dob.After(time.Now()) {
		reject(c, "Date of birth must be a valid date in the past")
		return
	}
	if err := NewRepository(h.db).UpsertPrimary(c.Request.Context(), employeeID, req); err != nil {
		fail(c)
		return
	}
	h.ScheduleCompletionRecompute(employeeID)
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Primary details updated", Data: nil})
}

// CreateEducation creates a new education entry for the authenticated employee.
func (h *Handler) CreateEducation(c *gin.Context) {
	employeeID, ok := employeeClaim(c)
	if !ok {
		unauthorized(c)
		return
	}
	var req EducationRequest
	if c.ShouldBindJSON(&req) != nil {
		reject(c, "Education details are invalid")
		return
	}
	if req.EducationLevel == "" {
		req.EducationLevel = "other"
	}
	if h.validator.Struct(req) != nil || req.YearOfCompletion < req.YearOfJoining {
		reject(c, "Education details are invalid")
		return
	}
	id, err := NewRepository(h.db).CreateEducation(c.Request.Context(), employeeID, req)
	if err != nil {
		fail(c)
		return
	}
	h.ScheduleCompletionRecompute(employeeID)
	c.JSON(http.StatusCreated, StandardResponse{Code: 0, Message: "Education entry created", Data: gin.H{"id": id}})
}

// UpdateEducation updates an education entry owned by the authenticated employee.
func (h *Handler) UpdateEducation(c *gin.Context) { h.mutateEducation(c, false) }

// DeleteEducation deletes an education entry owned by the authenticated employee.
func (h *Handler) DeleteEducation(c *gin.Context) { h.mutateEducation(c, true) }

// mutateEducation performs ownership checks before updating or deleting an education entry.
func (h *Handler) mutateEducation(c *gin.Context, deleting bool) {
	employeeID, ok := employeeClaim(c)
	if !ok {
		unauthorized(c)
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 {
		reject(c, "Education ID is invalid")
		return
	}
	repo := NewRepository(h.db)
	owner, err := repo.EducationOwner(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, ErrEmployeeNotFound) {
			notFound(c)
		} else {
			fail(c)
		}
		return
	}
	if owner != employeeID {
		notFound(c)
		return
	}
	if deleting {
		if err := repo.DeleteEducation(c.Request.Context(), id); err != nil {
			fail(c)
			return
		}
		// Profile completion may change after a record is removed.
		h.ScheduleCompletionRecompute(employeeID)
		c.Status(http.StatusNoContent)
		return
	}
	var req EducationRequest
	if c.ShouldBindJSON(&req) != nil {
		reject(c, "Education details are invalid")
		return
	}
	if req.EducationLevel == "" {
		req.EducationLevel = "other"
	}
	if h.validator.Struct(req) != nil || req.YearOfCompletion < req.YearOfJoining {
		reject(c, "Education details are invalid")
		return
	}
	if err := repo.UpdateEducation(c.Request.Context(), id, req); err != nil {
		fail(c)
		return
	}
	h.ScheduleCompletionRecompute(employeeID)
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Education entry updated", Data: nil})
}

// CreateExperience creates a work experience entry for the authenticated employee.
func (h *Handler) CreateExperience(c *gin.Context) {
	employeeID, ok := employeeClaim(c)
	if !ok {
		unauthorized(c)
		return
	}
	var req ExperienceRequest
	if c.ShouldBindJSON(&req) != nil || h.validator.Struct(req) != nil {
		reject(c, "Experience details are invalid")
		return
	}
	start, end, err := validateExperienceDates(req)
	if err != nil {
		reject(c, err.Error())
		return
	}
	id, err := NewRepository(h.db).CreateExperience(c.Request.Context(), employeeID, req, start, end)
	if err != nil {
		fail(c)
		return
	}
	h.ScheduleCompletionRecompute(employeeID)
	c.JSON(http.StatusCreated, StandardResponse{Code: 0, Message: "Experience entry created", Data: gin.H{"id": id}})
}

// UpdateExperience updates a work experience entry owned by the authenticated employee.
func (h *Handler) UpdateExperience(c *gin.Context) { h.mutateExperience(c, false) }

// DeleteExperience deletes a work experience entry owned by the authenticated employee.
func (h *Handler) DeleteExperience(c *gin.Context) { h.mutateExperience(c, true) }

// mutateExperience performs ownership checks before updating or deleting an experience entry.
func (h *Handler) mutateExperience(c *gin.Context, deleting bool) {
	employeeID, ok := employeeClaim(c)
	if !ok {
		unauthorized(c)
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 {
		reject(c, "Experience ID is invalid")
		return
	}
	repo := NewRepository(h.db)
	owner, err := repo.ExperienceOwner(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, ErrEmployeeNotFound) {
			notFound(c)
		} else {
			fail(c)
		}
		return
	}
	if owner != employeeID {
		notFound(c)
		return
	}
	if deleting {
		if err := repo.DeleteExperience(c.Request.Context(), id); err != nil {
			fail(c)
			return
		}
		h.ScheduleCompletionRecompute(employeeID)
		c.Status(http.StatusNoContent)
		return
	}
	var req ExperienceRequest
	if c.ShouldBindJSON(&req) != nil || h.validator.Struct(req) != nil {
		reject(c, "Experience details are invalid")
		return
	}
	start, end, err := validateExperienceDates(req)
	if err != nil {
		reject(c, err.Error())
		return
	}
	if err := repo.UpdateExperience(c.Request.Context(), id, req, start, end); err != nil {
		fail(c)
		return
	}
	h.ScheduleCompletionRecompute(employeeID)
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Experience entry updated", Data: nil})
}

// validateExperienceDates validates start/end dates and handles current employment.
func validateExperienceDates(req ExperienceRequest) (time.Time, *time.Time, error) {
	start, err := time.Parse("2006-01-02", req.StartDate)
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("start_date must use YYYY-MM-DD")
	}
	if req.CurrentlyWorking {
		return start, nil, nil
	}
	if req.EndDate == "" {
		return time.Time{}, nil, fmt.Errorf("end_date is required when currently_working is false")
	}
	end, err := time.Parse("2006-01-02", req.EndDate)
	if err != nil || end.Before(start) {
		return time.Time{}, nil, fmt.Errorf("end_date must be a valid date on or after start_date")
	}
	return start, &end, nil
}

// unauthorized sends the standard authentication-required error.
func unauthorized(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusUnauthorized, StandardResponse{Code: 40101, Message: "Authentication claims are required"})
}

func forbidden(c *gin.Context, message string) {
	c.AbortWithStatusJSON(http.StatusForbidden, StandardResponse{Code: 40301, Message: message})
}

// authenticatedEmployeeID requires a token and prevents callers from reading another employee's completion data.
func authenticatedEmployeeID(c *gin.Context, requestedID string) (string, bool) {
	employeeID, ok := employeeClaim(c)
	if !ok {
		unauthorized(c)
		return "", false
	}
	if requestedID = strings.TrimSpace(requestedID); requestedID != "" && !strings.EqualFold(requestedID, employeeID) {
		forbidden(c, "Employee ID must match the authenticated employee")
		return "", false
	}
	return employeeID, true
}

// UpdateContact validates and updates an employee's contact information.
func (h *Handler) UpdateContact(c *gin.Context) {
	employeeID, ok := employeeClaim(c)
	if !ok {
		unauthorized(c)
		return
	}

	var req ContactRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		reject(c, "Invalid contact request")
		return
	}
	if requestedID := strings.TrimSpace(req.EmployeeID); requestedID != "" && !strings.EqualFold(requestedID, employeeID) {
		forbidden(c, "Employee ID must match the authenticated employee")
		return
	}
	req.EmployeeID = employeeID

	req.PersonalEmail = strings.TrimSpace(req.PersonalEmail)

	if !uuidPattern.MatchString(req.EmployeeID) ||
		!phonePattern.MatchString(strings.TrimSpace(req.MobileNo)) ||
		(req.WorkNo != "" && !phonePattern.MatchString(strings.TrimSpace(req.WorkNo))) {
		reject(c, "Contact details are invalid")
		return
	}

	if _, err := mail.ParseAddress(req.PersonalEmail); err != nil {
		reject(c, "Contact details are invalid")
		return
	}

	tag, err := h.db.Exec(
		c.Request.Context(),
		`UPDATE employees
		 SET personal_email=$1, mobile_no=$2, work_no=$3,
		     onboarding_contact_submitted=TRUE, updated_at=NOW()
		 WHERE id=$4`,
		req.PersonalEmail,
		strings.TrimSpace(req.MobileNo),
		strings.TrimSpace(req.WorkNo),
		req.EmployeeID,
	)

	if err != nil {
		fail(c)
		return
	}

	if tag.RowsAffected() == 0 {
		notFound(c)
		return
	}
	h.ScheduleCompletionRecompute(req.EmployeeID)
	c.JSON(http.StatusOK, gin.H{"message": "Contact details updated"})
}

// UpdateIdentity validates, encrypts where required, and upserts an identity document.
func (h *Handler) UpdateIdentity(c *gin.Context) {
	employeeID, ok := employeeClaim(c)
	if !ok {
		unauthorized(c)
		return
	}

	var req IdentityRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		reject(c, "Invalid identity request")
		return
	}
	if requestedID := strings.TrimSpace(req.EmployeeID); requestedID != "" && !strings.EqualFold(requestedID, employeeID) {
		forbidden(c, "Employee ID must match the authenticated employee")
		return
	}
	req.EmployeeID = employeeID

	req.DocType = strings.ToUpper(strings.TrimSpace(req.DocType))

	if !uuidPattern.MatchString(req.EmployeeID) {
		reject(c, "Employee ID is invalid")
		return
	}

	req.DocNumber = strings.TrimSpace(req.DocNumber)
	storedNumber := req.DocNumber

	switch req.DocType {
	case "AADHAAR":
		if !aadhaarPattern.MatchString(req.DocNumber) {
			reject(c, "Aadhaar number must contain 12 digits")
			return
		}
		// Aadhaar numbers are encrypted before persistence.
		var err error
		storedNumber, err = utils.AESEncrypt(req.DocNumber, h.aesKey)

		if err != nil {
			fail(c)
			return
		}

	case "PAN":
		if !panPattern.MatchString(req.DocNumber) {
			reject(c, "PAN number is invalid")
			return
		}
		// Store PAN in uppercase and encrypt it at rest.
		var err error
		storedNumber, err = utils.AESEncrypt(strings.ToUpper(req.DocNumber), h.aesKey)

		if err != nil {
			fail(c)
			return
		}

	default:
		if req.DocType == "" || len(req.DocType) > 40 {
			reject(c, "Document type is invalid")
			return
		}
	}

	_, err := h.db.Exec(
		c.Request.Context(),
		`INSERT INTO employee_identity_documents
		 (employee_id, doc_type, doc_number, updated_at)
		 VALUES ($1,$2,$3,NOW())
		 ON CONFLICT (employee_id, doc_type)
		 DO UPDATE SET
		 doc_number=EXCLUDED.doc_number,
		 updated_at=NOW()`,
		req.EmployeeID,
		req.DocType,
		storedNumber,
	)

	if err != nil {
		fail(c)
		return
	}
	h.ScheduleCompletionRecompute(req.EmployeeID)
	c.JSON(http.StatusOK, gin.H{"message": "Identity document saved"})
}

// GetCompletion returns the employee's onboarding completion status.
func (h *Handler) GetCompletion(c *gin.Context) {
	employeeID, ok := authenticatedEmployeeID(c, c.Query("employee_id"))
	if !ok {
		return
	}

	if !uuidPattern.MatchString(employeeID) {
		reject(c, "Employee ID is invalid")
		return
	}

	result, err := NewRepository(h.db).GetCompletion(
		c.Request.Context(),
		employeeID,
	)

	if err != nil {
		fail(c)
		return
	}

	c.JSON(http.StatusOK, result)
}

// UpdateAddresses validates and replaces both current and permanent addresses.
func (h *Handler) UpdateAddresses(c *gin.Context) {
	employeeID, ok := employeeClaim(c)
	if !ok {
		unauthorized(c)
		return
	}

	var req AddressesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		reject(c, "Invalid addresses request")
		return
	}
	if requestedID := strings.TrimSpace(req.EmployeeID); requestedID != "" && !strings.EqualFold(requestedID, employeeID) {
		forbidden(c, "Employee ID must match the authenticated employee")
		return
	}
	req.EmployeeID = employeeID

	if !uuidPattern.MatchString(req.EmployeeID) {
		reject(c, "Employee ID is invalid")
		return
	}

	current, permanent := PrepareAddresses(req)

	if !validAddress(current) || !validAddress(permanent) {
		reject(c, "Both addresses must include a valid address, city, state, 6-digit postal code, and country")
		return
	}

	if err := saveAddresses(
		c.Request.Context(),
		h.db,
		req.EmployeeID,
		current,
		permanent,
	); err != nil {
		if err == ErrEmployeeNotFound {
			notFound(c)
		} else {
			fail(c)
		}
		return
	}
	h.ScheduleCompletionRecompute(req.EmployeeID)
	c.JSON(http.StatusOK, gin.H{"message": "Addresses updated"})
}

// UpdateRelations validates and replaces the employee's relation data.
func (h *Handler) UpdateRelations(c *gin.Context) {
	employeeID, ok := employeeClaim(c)
	if !ok {
		unauthorized(c)
		return
	}

	var req RelationsRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		reject(c, "Invalid relations request")
		return
	}
	if requestedID := strings.TrimSpace(req.EmployeeID); requestedID != "" && !strings.EqualFold(requestedID, employeeID) {
		forbidden(c, "Employee ID must match the authenticated employee")
		return
	}
	req.EmployeeID = employeeID

	if !uuidPattern.MatchString(req.EmployeeID) {
		reject(c, "Employee ID is invalid")
		return
	}

	if len(req.Children) > 20 ||
		!validRelation(req.Mother) ||
		!validRelation(req.Father) ||
		!validRelation(req.Spouse) {
		reject(c, "Relation details are invalid")
		return
	}

	for _, child := range req.Children {
		if !validRelation(RelationDTO(child)) {
			reject(c, "Child details are invalid")
			return
		}
	}
	// Serialize the validated relation DTOs as a single JSON profile payload.
	payload, err := json.Marshal(struct {
		Mother   RelationDTO `json:"mother"`
		Father   RelationDTO `json:"father"`
		Spouse   RelationDTO `json:"spouse"`
		Children []ChildDTO  `json:"children"`
	}{
		req.Mother,
		req.Father,
		req.Spouse,
		req.Children,
	})

	if err != nil {
		fail(c)
		return
	}

	if err := saveRelations(
		c.Request.Context(),
		h.db,
		req.EmployeeID,
		payload,
	); err != nil {
		if err == ErrEmployeeNotFound {
			notFound(c)
		} else {
			fail(c)
		}
		return
	}
	h.ScheduleCompletionRecompute(req.EmployeeID)
	c.JSON(http.StatusOK, gin.H{"message": "Relations updated"})
}

const EventOnboardingReminder = "EventOnboardingReminder"

// RemindEmployee is restricted to HR claims and dispatches a reminder event.
func (h *Handler) RemindEmployee(c *gin.Context) {
	if _, ok := employeeClaim(c); !ok {
		unauthorized(c)
		return
	}
	if !hasOnboardingAdminRole(c) {
		forbidden(c, "HR or Admin role is required")
		return
	}
	employeeID := c.Param("employeeId")
	if !uuidPattern.MatchString(employeeID) {
		reject(c, "Employee ID is invalid")
		return
	}
	if h.notifications == nil {
		fail(c)
		return
	}
	if err := h.notifications.Dispatch(c.Request.Context(), EventOnboardingReminder, employeeID); err != nil {
		fail(c)
		return
	}
	c.Status(http.StatusNoContent)
}

const (
	EventDocVerified = "EventDocVerified"
	EventDocRejected = "DocRejected"
)

// VerifyDocument lets HR admins verify or reject an employee document.
func (h *Handler) VerifyDocument(c *gin.Context) {
	claimsID, ok := employeeClaim(c)
	if !ok {
		unauthorized(c)
		return
	}
	owner, err := h.ownerFn(c.Request.Context(), claimsID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !strings.EqualFold(owner, claimsID)) {
		c.AbortWithStatusJSON(http.StatusForbidden, StandardResponse{Code: 40301, Message: "HR admin role is required"})
		return
	}
	if err != nil {
		fail(c)
		return
	}

	var req VerifyRequest
	if c.ShouldBindJSON(&req) != nil {
		reject(c, "Invalid document verification request")
		return
	}
	status, event, valid := verificationValues(req.Action)
	if !valid {
		reject(c, "Action must be VERIFY or REJECT")
		return
	}
	if h.notifications == nil {
		fail(c)
		return
	}

	documentID := c.Param("id")
	if documentID == "" {
		reject(c, "Document ID is invalid")
		return
	}
	var targetEmployee string
	if err := h.db.QueryRow(c.Request.Context(), `SELECT employee_id::text FROM employee_documents WHERE id=$1`, documentID).Scan(&targetEmployee); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			notFound(c)
		} else {
			fail(c)
		}
		return
	}
	rejectionNote := strings.TrimSpace(req.RejectionNote)
	if status == "VERIFIED" {
		rejectionNote = ""
	}
	tag, err := h.db.Exec(c.Request.Context(), `UPDATE employee_documents
 SET verification_status=$1, verified_by=$2, verified_at=NOW(), rejection_note=NULLIF($3,'')
 WHERE id=$4`, status, claimsID, rejectionNote, documentID)
	if err != nil {
		fail(c)
		return
	}
	if tag.RowsAffected() == 0 {
		notFound(c)
		return
	}
	if err := h.notifications.Dispatch(c.Request.Context(), event, targetEmployee); err != nil {
		fail(c)
		return
	}
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Document verification updated", Data: gin.H{"id": documentID, "verification_status": status}})
}

func verificationValues(action string) (status, event string, valid bool) {
	switch strings.ToUpper(strings.TrimSpace(action)) {
	case "VERIFY":
		return "VERIFIED", EventDocVerified, true
	case "REJECT":
		return "REJECTED", EventDocRejected, true
	default:
		return "", "", false
	}
}

const maxDocumentRequestBytes = 10 << 20

// ReuploadDocument replaces a rejected document for the authenticated employee.
func (h *Handler) ReuploadDocument(c *gin.Context) {
	employeeID, ok := employeeClaim(c)
	if !ok {
		unauthorized(c)
		return
	}
	documentID := c.Param("id")
	if documentID == "" {
		reject(c, "Document ID is invalid")
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxDocumentRequestBytes)
	if err := c.Request.ParseMultipartForm(maxDocumentRequestBytes); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			_ = c.Error(&middleware.AppError{Code: 41301, Message: "Document request exceeds 10 MiB", HTTPStatus: http.StatusRequestEntityTooLarge})
			c.Abort()
		} else {
			reject(c, "Invalid document re-upload request")
		}
		return
	}
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	category := strings.TrimSpace(c.PostForm("doc_category"))
	if !validDocumentCategory(category) {
		reject(c, "Document category is invalid")
		return
	}
	file, header, err := c.Request.FormFile("file")
	if err != nil {
		reject(c, "Document file is required")
		return
	}
	defer file.Close()
	fileName := strings.TrimSpace(path.Base(strings.ReplaceAll(header.Filename, "\\", "/")))
	if fileName == "" || fileName == "." || fileName == ".." || strings.ContainsAny(fileName, "\x00\r\n") || len(fileName) > 255 {
		reject(c, "Document file name is invalid")
		return
	}
	result, err := h.documentService.Reupload(c.Request.Context(), employeeID, documentID, category, fileName, file)
	switch {
	case errors.Is(err, ErrDocumentNotFound):
		notFound(c)
	case errors.Is(err, ErrDocumentStorageUnavailable):
		_ = c.Error(&middleware.AppError{Code: 50301, Message: "Document storage is not configured", HTTPStatus: http.StatusServiceUnavailable})
		c.Abort()
	case errors.Is(err, ErrDocumentStorageFailure):
		_ = c.Error(&middleware.AppError{Code: 50201, Message: "Unable to update document storage", HTTPStatus: http.StatusBadGateway})
		c.Abort()
	case errors.Is(err, ErrDocumentAlreadySubmitted):
		_ = c.Error(&middleware.AppError{Code: 40901, Message: "document already submitted or verified", HTTPStatus: http.StatusConflict})
		c.Abort()
	case errors.Is(err, ErrInvalidDocumentCategory):
		reject(c, "Document category is invalid")
	case err != nil:
		fail(c)
	default:
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Document re-uploaded", Data: result})
	}
}

func validDocumentCategory(category string) bool {
	if category == "" || len(category) > 64 {
		return false
	}
	for _, char := range category {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-' || char == '_') {
			return false
		}
	}
	return true
}

// roleClaim reads the role from supported claims formats and the Gin role context.
func roleClaim(c *gin.Context) string {
	if value, ok := c.Get("claims"); ok {
		switch claim := value.(type) {
		case map[string]any:
			if role, ok := claim["role"].(string); ok && role != "" {
				return role
			}
			if role, ok := claim["Role"].(string); ok {
				return role
			}
		case map[string]string:
			if role := claim["role"]; role != "" {
				return role
			}
			return claim["Role"]
		case Claims:
			return claim.Role
		case *Claims:
			if claim != nil {
				return claim.Role
			}
		}
	}
	if role, exists := c.Get("role"); exists {
		if value, ok := role.(string); ok {
			return value
		}
	}
	return ""
}

// hasHRRole checks whether the authenticated role is an HR role.
func hasHRRole(c *gin.Context) bool {
	return isHRRole(roleClaim(c))
}

// hasOnboardingAdminRole allows HR staff and application administrators to view onboarding administration data.
func hasOnboardingAdminRole(c *gin.Context) bool {
	role := strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(roleClaim(c)), "-", "_"), " ", "_"))
	return isHRRole(role) || role == "ADMIN" || role == "HR_ADMIN"
}

// requireOnboardingAdmin requires an authenticated HR or administrator account.
func requireOnboardingAdmin(c *gin.Context) bool {
	if _, ok := employeeClaim(c); !ok {
		unauthorized(c)
		return false
	}
	if !hasOnboardingAdminRole(c) {
		forbidden(c, "HR or Admin role is required")
		return false
	}
	return true
}

// isHRRole normalizes role names and accepts the supported HR role values.
func isHRRole(role string) bool {
	role = strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(role), "-", "_"), " ", "_"))
	return role == "HR" || role == "HR_MANAGER"
}

// Claims contains the authentication fields used by onboarding handlers.
type Claims struct {
	EmployeeID string `json:"employee_id"`
	Role       string `json:"role"`
}

// validAddress verifies required address fields and their configured length limits.
func validAddress(address AddressDTO) bool {
	return len(address.AddressLine) > 0 &&
		len(address.AddressLine) <= 200 &&
		len(address.City) > 0 &&
		len(address.City) <= 100 &&
		len(address.State) > 0 &&
		len(address.State) <= 100 &&
		postalCodePattern.MatchString(address.PostalCode) &&
		len(address.Country) > 0 &&
		len(address.Country) <= 100
}

// validRelation verifies relation name length and validates an optional Indian mobile number.
func validRelation(relation RelationDTO) bool {
	return len(strings.TrimSpace(relation.Name)) <= 100 &&
		len(relation.Phone) <= 10 &&
		(relation.Phone == "" || relationPhonePattern.MatchString(relation.Phone))
}

// reject aborts the request with a standardized bad-request application error.
func reject(c *gin.Context, message string) {
	_ = c.Error(&middleware.AppError{
		Code:       40001,
		Message:    message,
		HTTPStatus: http.StatusBadRequest,
	})
	c.Abort()
}

// notFound aborts the request with the standardized missing-employee error.
func notFound(c *gin.Context) {
	_ = c.Error(&middleware.AppError{
		Code:       40402,
		Message:    "Employee not found",
		HTTPStatus: http.StatusNotFound,
	})
	c.Abort()
}

// fail aborts the request with the standardized onboarding persistence error.
func fail(c *gin.Context) {
	_ = c.Error(&middleware.AppError{
		Code:       50002,
		Message:    "Could not save onboarding data",
		HTTPStatus: http.StatusInternalServerError,
	})
	c.Abort()
}

func (h *Handler) UploadDocument(c *gin.Context) {

	value, exists := c.Get("claims")
	if !exists {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
			"error": "Authentication required",
		})
		return
	}

	var employeeID string

	switch claim := value.(type) {
	case Claims:
		employeeID = claim.EmployeeID
	case *Claims:
		if claim != nil {
			employeeID = claim.EmployeeID
		}
	case map[string]any:
		employeeID, _ = claim["employee_id"].(string)
	case map[string]string:
		employeeID = claim["employee_id"]
	}

	if employeeID == "" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
			"error": "Invalid employee authentication",
		})
		return
	}

	if h.storage == nil {
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
			"error": "Document storage is unavailable",
		})
		return
	}

	// Maximum individual file size: 5 MB.
	const maxFileSize int64 = 5 << 20

	// Allow 1 MB extra for multipart boundaries and form fields.
	const maxRequestSize int64 = maxFileSize + (1 << 20)

	// Limit the complete HTTP request body.
	c.Request.Body = http.MaxBytesReader(
		c.Writer,
		c.Request.Body,
		maxRequestSize,
	)

	// Parse multipart data before accessing form fields or files.
	if err := c.Request.ParseMultipartForm(maxFileSize); err != nil {
		status := http.StatusBadRequest

		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			status = http.StatusRequestEntityTooLarge
		}

		c.AbortWithStatusJSON(status, gin.H{
			"error": "Invalid upload or request size exceeded",
		})
		return
	}

	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}

	documentType := strings.TrimSpace(c.PostForm("document_type"))
	if documentType == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
			"error": "Document type is required",
		})
		return
	}

	fileHeader, err := c.FormFile("file")
	if err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
			"error": "Please upload a file",
		})
		return
	}

	// Validate the actual file size.
	if fileHeader.Size <= 0 || fileHeader.Size > maxFileSize {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
			"error": "File size must be between 1 byte and 5 MB",
		})
		return
	}

	file, err := fileHeader.Open()
	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
			"error": "Could not read uploaded file",
		})
		return
	}
	defer file.Close()

	randomID := make([]byte, 16)
	if _, err := rand.Read(randomID); err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
			"error": "Could not generate file identifier",
		})
		return
	}

	key := "onboarding-documents/" + employeeID + "/" +
		hex.EncodeToString(randomID) + "-" +
		filepath.Base(fileHeader.Filename)

	ctx := c.Request.Context()

	fileURL, err := h.storage.Upload(ctx, file, key)
	if err != nil {
		_ = c.Error(err)
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
			"error": "Could not upload document",
		})
		return
	}

	var documentID int64

	mimeType := fileHeader.Header.Get("Content-Type")

	err = h.db.QueryRow(ctx, `
        INSERT INTO employee_documents
        (
            employee_id,
            document_type,
            file_name,
            storage_key,
            mime_type,
            file_size_bytes,
            doc_category,
            s3_url,
            verification_status
        )
        VALUES ($1, $2, $3, $4, $5, $6, $2, $7, 'PENDING')
        RETURNING id
    `,
		employeeID,
		documentType,
		filepath.Base(fileHeader.Filename),
		key,
		mimeType,
		fileHeader.Size,
		fileURL,
	).Scan(&documentID)

	if err != nil {
		_ = h.storage.Delete(ctx, key)

		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
			"error": "Could not save document information",
		})
		return
	}

	h.ScheduleCompletionRecompute(employeeID)

	c.JSON(http.StatusCreated, gin.H{
		"id":                  documentID,
		"document_type":       documentType,
		"file_name":           filepath.Base(fileHeader.Filename),
		"storage_key":         key,
		"mime_type":           mimeType,
		"file_size_bytes":     fileHeader.Size,
		"verification_status": "PENDING",
	})
}

func (h *Handler) GetDocuments(c *gin.Context) {
	// 1. Get employee ID from authentication claims
	value, exists := c.Get("claims")
	if !exists {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
			"error": "Authentication required",
		})
		return
	}

	var employeeID string

	switch claim := value.(type) {
	case Claims:
		employeeID = claim.EmployeeID
	case *Claims:
		if claim != nil {
			employeeID = claim.EmployeeID
		}
	case map[string]any:
		employeeID, _ = claim["employee_id"].(string)
	case map[string]string:
		employeeID = claim["employee_id"]
	}

	if employeeID == "" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
			"error": "Invalid employee authentication",
		})
		return
	}

	// 2. Fetch documents belonging to this employee
	rows, err := h.db.Query(c.Request.Context(), `
        SELECT
            id,
            document_type,
            file_name,
            storage_key,
            COALESCE(mime_type, ''),
            COALESCE(file_size_bytes, 0),
            verification_status,
            COALESCE(rejection_note, ''),
            created_at
        FROM employee_documents
        WHERE employee_id = $1
        ORDER BY created_at DESC
    `, employeeID)

	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
			"error": "Could not fetch documents",
		})
		return
	}
	defer rows.Close()

	// 3. Scan database rows into DTOs
	documents := make([]DocumentDTO, 0)

	for rows.Next() {
		var document DocumentDTO

		err := rows.Scan(
			&document.ID,
			&document.DocumentType,
			&document.FileName,
			&document.StorageKey,
			&document.MimeType,
			&document.FileSizeBytes,
			&document.VerificationStatus,
			&document.RejectionNote,
			&document.CreatedAt,
		)

		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
				"error": "Could not read document information",
			})
			return
		}

		documents = append(documents, document)
	}

	if err := rows.Err(); err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
			"error": "Could not fetch documents",
		})
		return
	}

	// 4. Return documents
	c.JSON(http.StatusOK, gin.H{
		"documents": documents,
	})
}

func (h *Handler) DeleteDocument(c *gin.Context) {
	// 1. Get employee ID from authentication claims
	value, exists := c.Get("claims")
	if !exists {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
			"error": "Authentication required",
		})
		return
	}

	var employeeID string

	switch claim := value.(type) {
	case Claims:
		employeeID = claim.EmployeeID
	case *Claims:
		if claim != nil {
			employeeID = claim.EmployeeID
		}
	case map[string]any:
		employeeID, _ = claim["employee_id"].(string)
	case map[string]string:
		employeeID = claim["employee_id"]
	}

	if employeeID == "" {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
			"error": "Invalid employee authentication",
		})
		return
	}

	// 2. Read and validate document ID
	documentID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || documentID <= 0 {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
			"error": "Invalid document ID",
		})
		return
	}

	if h.storage == nil {
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
			"error": "Document storage is unavailable",
		})
		return
	}

	ctx := c.Request.Context()

	// 3. Get storage key only if this document belongs to employee
	var storageKey string

	err = h.db.QueryRow(ctx, `
        SELECT storage_key
        FROM employee_documents
        WHERE id = $1 AND employee_id = $2
    `, documentID, employeeID).Scan(&storageKey)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{
				"error": "Document not found",
			})
			return
		}

		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
			"error": "Could not find document",
		})
		return
	}

	// 4. Delete object from S3
	if err := h.storage.Delete(ctx, storageKey); err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
			"error": "Could not delete document from storage",
		})
		return
	}

	// 5. Delete record from PostgreSQL
	_, err = h.db.Exec(ctx, `
        DELETE FROM employee_documents
        WHERE id = $1 AND employee_id = $2
    `, documentID, employeeID)

	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
			"error": "Could not delete document record",
		})
		return
	}

	// 6. Recompute onboarding completion
	h.ScheduleCompletionRecompute(employeeID)

	c.JSON(http.StatusOK, gin.H{
		"message": "Document deleted successfully",
	})
}
