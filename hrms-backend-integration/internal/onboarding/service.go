package onboarding

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AddressDTO is one address supplied by the onboarding form.
type AddressDTO struct {
	AddressLine string `json:"addressLine" binding:"required,max=255"`
	City        string `json:"city" binding:"required,max=100"`
	State       string `json:"state" binding:"required,max=100"`
	PostalCode  string `json:"postalCode" binding:"required,len=6,numeric"`
	Country     string `json:"country" binding:"required,max=100"`
}

// AddressesRequest contains the current and permanent address payload for an employee.
type AddressesRequest struct {
	EmployeeID      string     `json:"employee_id"`
	Current         AddressDTO `json:"current" binding:"required"`
	Permanent       AddressDTO `json:"permanent" binding:"required"`
	CopyFromCurrent bool       `json:"copyFromCurrent"`
}

// RelationDTO describes a relative and their optional phone number.
type RelationDTO struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
}

// ChildDTO describes a child entry stored in the onboarding relations payload.
type ChildDTO struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
}

// RelationsRequest contains the employee's immediate family relation details.
type RelationsRequest struct {
	EmployeeID string      `json:"employee_id"`
	Mother     RelationDTO `json:"mother"`
	Father     RelationDTO `json:"father"`
	Spouse     RelationDTO `json:"spouse"`
	Children   []ChildDTO  `json:"children"`
}

type DocumentDTO struct {
	ID                 int64     `json:"id"`
	DocumentType       string    `json:"document_type"`
	FileName           string    `json:"file_name"`
	StorageKey         string    `json:"storage_key"`
	MimeType           string    `json:"mime_type"`
	FileSizeBytes      int64     `json:"file_size_bytes"`
	VerificationStatus string    `json:"verification_status"`
	RejectionNote      string    `json:"rejection_note,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
}

// PrepareAddresses applies the form's copy-current choice.
func PrepareAddresses(req AddressesRequest) (AddressDTO, AddressDTO) {
	current := normalizeAddress(req.Current)
	permanent := normalizeAddress(req.Permanent)

	if req.CopyFromCurrent {
		permanent = current
	}

	return current, permanent
}

// normalizeAddress trims address fields before validation and persistence.
func normalizeAddress(address AddressDTO) AddressDTO {
	address.AddressLine = strings.TrimSpace(address.AddressLine)
	address.City = strings.TrimSpace(address.City)
	address.State = strings.TrimSpace(address.State)
	address.PostalCode = strings.TrimSpace(address.PostalCode)
	address.Country = strings.TrimSpace(address.Country)

	return address
}

// CompletionDTO summarizes the onboarding sections currently backed by this API.
type CompletionDTO struct {
	EmployeeID          string          `json:"employee_id"`
	Steps               map[string]bool `json:"steps"`
	CompletedSteps      int             `json:"completed_steps"`
	TotalSteps          int             `json:"total_steps"`
	Percentage          int             `json:"percentage"`
	HasRejectedDocument bool            `json:"has_rejected_document"`
}

// cachedCompletion wraps a completion snapshot with its cache expiration time.
type cachedCompletion struct {
	value     CompletionDTO
	expiresAt time.Time
}

// completionCache stores completion snapshots in memory by employee ID.
var completionCache sync.Map

// completionCacheTTL controls how long a completion snapshot remains reusable.
const completionCacheTTL = time.Hour

// recomputeAndCache refreshes the in-memory completion snapshot for one employee.
func recomputeAndCache(ctx context.Context, db *pgxpool.Pool, employeeID string) error {
	dto, err := NewRepository(db).GetCompletion(ctx, employeeID)
	if err != nil {
		return err
	}
	completionCache.Store(employeeID, cachedCompletion{value: dto, expiresAt: time.Now().Add(completionCacheTTL)})
	return nil
}

// CachedCompletion returns a non-expired cached snapshot, if one is available.
func CachedCompletion(employeeID string) (CompletionDTO, bool) {
	value, ok := completionCache.Load(employeeID)
	if !ok {
		return CompletionDTO{}, false
	}
	entry, ok := value.(cachedCompletion)
	if !ok || time.Now().After(entry.expiresAt) {
		completionCache.Delete(employeeID)
		return CompletionDTO{}, false
	}
	return entry.value, true
}

// ScheduleCompletionRecompute invalidates the old snapshot and recomputes in the background.
func (h *Handler) ScheduleCompletionRecompute(employeeID string) {
	completionCache.Delete(employeeID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := recomputeAndCache(ctx, h.db, employeeID); err != nil {
			log.Printf("recompute onboarding completion for employee %s: %v", employeeID, err)
		}
	}()
}
