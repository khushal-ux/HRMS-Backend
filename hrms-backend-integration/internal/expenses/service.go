// Package expenses contains expense application logic.
package expenses

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"mime/multipart"
	"strings"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

var ErrNotFound = errors.New("expense not found")
var ErrExpenseNotFound = ErrNotFound
var ErrOwnership = errors.New("expense ownership check failed")
var ErrNotDraft = errors.New("expense is not a draft")
var ErrExpenseNotDraft = ErrNotDraft
var ErrInvalidClaim = errors.New("invalid expense claim")
var ErrInvalidExchangeRate = errors.New("exchange rate must be greater than zero")
var ErrStorageUnavailable = errors.New("receipt storage is unavailable")
var ErrInvalidDocumentCategory = errors.New("invalid document category")

type ReceiptDTO struct {
	S3URL string `json:"s3_url"`
}

type ClaimMeta struct {
	Page  int `json:"page"`
	Total int `json:"total"`
	Limit int `json:"limit"`
}
type StorageService interface {
	Upload(context.Context, multipart.File, string) (string, error)
}
type EventDispatcher interface {
	Dispatch(context.Context, string, string) error
}
type Service struct {
	repo       *Repository
	ownerFn    func(context.Context, string) (string, string, error)
	storage    StorageService
	dispatcher EventDispatcher
	logger     *zap.Logger
}

func NewService(repo *Repository, ownerFn func(context.Context, string) (string, string, error), storage ...StorageService) *Service {
	service := &Service{repo: repo, ownerFn: ownerFn}
	if len(storage) > 0 {
		service.storage = storage[0]
	}
	return service
}
func (s *Service) SetOverdueDependencies(dispatcher EventDispatcher, logger *zap.Logger) {
	s.dispatcher, s.logger = dispatcher, logger
}

const EventAdvanceOverdue = "EventAdvanceOverdue"

func (s *Service) CheckOverdueAdvances(ctx context.Context) (int, error) {
	advances, err := s.repo.OverdueAdvances(ctx)
	if err != nil {
		return 0, err
	}
	var dispatchErr error
	for _, advance := range advances {
		if s.dispatcher == nil {
			continue
		}
		if err := s.dispatcher.Dispatch(ctx, EventAdvanceOverdue, advance.EmployeeID); err != nil {
			if dispatchErr == nil {
				dispatchErr = err
			}
		}
		if advance.ManagerID != "" {
			if err := s.dispatcher.Dispatch(ctx, EventAdvanceOverdue, advance.ManagerID); err != nil && dispatchErr == nil {
				dispatchErr = err
			}
		}
	}
	if s.logger != nil {
		s.logger.Info("checked overdue expense advances", zap.Int("count", len(advances)))
		if dispatchErr != nil {
			s.logger.Warn("some overdue advance events could not be dispatched", zap.Error(dispatchErr))
		}
	} else {
		log.Printf("checked overdue expense advances count=%d", len(advances))
	}
	return len(advances), dispatchErr
}
func (s *Service) Create(ctx context.Context, employeeID string, req CreateExpenseRequest) (string, error) {
	if req.Currency == "" {
		req.Currency = "INR"
	}
	if !req.exchangeRateSet {
		req.ExchangeRate = 1
	} else if req.ExchangeRate <= 0 {
		return "", ErrInvalidExchangeRate
	}
	if req.ExchangeRate <= 0 {
		return "", ErrInvalidExchangeRate
	}
	return s.repo.Create(ctx, employeeID, req)
}
func (s *Service) List(ctx context.Context, employeeID, status string) ([]ExpenseItemDTO, error) {
	return s.repo.List(ctx, employeeID, strings.ToUpper(status))
}
func (s *Service) Categories(ctx context.Context) ([]CategoryDTO, error) {
	return s.repo.Categories(ctx)
}
func (s *Service) Reports(ctx context.Context, filters map[string]string) (ReportsDTO, error) {
	return s.repo.Reports(ctx, filters)
}
func (s *Service) Update(ctx context.Context, id, employeeID string, req UpdateExpenseRequest) error {
	owner, status, err := s.ownerFn(ctx, id)
	if err != nil {
		return ErrNotFound
	}
	if owner != employeeID {
		return ErrOwnership
	}
	if status != "DRAFT" {
		return ErrNotDraft
	}
	return s.repo.UpdateDraft(ctx, id, employeeID, req)
}
func (s *Service) Delete(ctx context.Context, id, employeeID string) error {
	owner, status, err := s.ownerFn(ctx, id)
	if err != nil {
		return ErrNotFound
	}
	if owner != employeeID {
		return ErrOwnership
	}
	if status != "DRAFT" {
		return ErrNotDraft
	}
	return s.repo.DeleteDraft(ctx, id, employeeID)
}

func (s *Service) UploadReceipt(ctx context.Context, employeeID, category string, file multipart.File) (ReceiptDTO, error) {
	employeeUUID, err := uuid.Parse(employeeID)
	if err != nil {
		return ReceiptDTO{}, fmt.Errorf("invalid authenticated employee ID")
	}
	category = strings.TrimSpace(category)
	if category == "" || len(category) > 64 {
		return ReceiptDTO{}, ErrInvalidDocumentCategory
	}
	for _, char := range category {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-' || char == '_') {
			return ReceiptDTO{}, ErrInvalidDocumentCategory
		}
	}
	if s.storage == nil {
		return ReceiptDTO{}, ErrStorageUnavailable
	}
	var randomID [16]byte
	if _, err := rand.Read(randomID[:]); err != nil {
		return ReceiptDTO{}, fmt.Errorf("generate receipt key: %w", err)
	}
	key := "receipts/" + employeeUUID.String() + "/" + category + "/" + hex.EncodeToString(randomID[:])
	url, err := s.storage.Upload(ctx, file, key)
	if err != nil {
		return ReceiptDTO{}, fmt.Errorf("upload receipt: %w", err)
	}
	return ReceiptDTO{S3URL: url}, nil
}

func (s *Service) SubmitClaim(ctx context.Context, employeeID string, ids []uuid.UUID) (ClaimDTO, error) {
	if len(ids) == 0 {
		return ClaimDTO{}, ErrInvalidClaim
	}
	seen := make(map[uuid.UUID]struct{}, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			return ClaimDTO{}, ErrInvalidClaim
		}
		if _, exists := seen[id]; exists {
			return ClaimDTO{}, ErrInvalidClaim
		}
		seen[id] = struct{}{}
	}
	return s.repo.SubmitClaim(ctx, employeeID, ids)
}

func (s *Service) ListClaims(ctx context.Context, employeeID string, page, limit int) ([]ClaimSummaryDTO, int, error) {
	return s.repo.ListClaims(ctx, employeeID, page, limit)
}
