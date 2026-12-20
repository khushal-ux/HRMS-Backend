package onboarding

import (
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrDocumentNotFound           = errors.New("document not found")
	ErrDocumentAlreadySubmitted   = errors.New("document already submitted or verified")
	ErrDocumentStorageUnavailable = errors.New("document storage is unavailable")
	ErrDocumentStorageFailure     = errors.New("document storage operation failed")
	ErrInvalidDocumentCategory    = errors.New("invalid document category")
)

type DocumentStorage interface {
	Delete(context.Context, string) error
	Upload(context.Context, multipart.File, string) (string, error)
}

type DocumentReuploadResult struct {
	ID                 string `json:"id"`
	S3URL              string `json:"s3_url"`
	VerificationStatus string `json:"verification_status"`
}

type DocumentService struct {
	db      *pgxpool.Pool
	storage DocumentStorage
}

func NewDocumentService(db *pgxpool.Pool, storage DocumentStorage) *DocumentService {
	return &DocumentService{db: db, storage: storage}
}

func (s *DocumentService) Reupload(ctx context.Context, employeeID, documentID, category, fileName string, file multipart.File) (DocumentReuploadResult, error) {
	category = strings.TrimSpace(category)
	if !validDocumentCategory(category) {
		return DocumentReuploadResult{}, ErrInvalidDocumentCategory
	}

	var storedID, oldURL, status string
	err := s.db.QueryRow(ctx, `SELECT id::text, s3_url, verification_status
 FROM employee_documents WHERE employee_id=$1 AND doc_category=$2`, employeeID, category).Scan(&storedID, &oldURL, &status)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !strings.EqualFold(storedID, documentID)) {
		return DocumentReuploadResult{}, ErrDocumentNotFound
	}
	if err != nil {
		return DocumentReuploadResult{}, fmt.Errorf("load employee document for re-upload: %w", err)
	}
	if status != "REJECTED" {
		return DocumentReuploadResult{}, ErrDocumentAlreadySubmitted
	}
	if s.storage == nil {
		return DocumentReuploadResult{}, ErrDocumentStorageUnavailable
	}
	employeeUUID, err := uuid.Parse(employeeID)
	if err != nil {
		return DocumentReuploadResult{}, fmt.Errorf("parse employee ID for replacement object key: %w", err)
	}
	fileID, err := uuid.NewRandom()
	if err != nil {
		return DocumentReuploadResult{}, fmt.Errorf("generate re-upload object key: %w", err)
	}
	key := "documents/" + employeeUUID.String() + "/" + category + "/" + fileID.String()
	if err := s.storage.Delete(ctx, oldURL); err != nil {
		return DocumentReuploadResult{}, fmt.Errorf("%w: delete rejected document: %w", ErrDocumentStorageFailure, err)
	}
	newURL, err := s.storage.Upload(ctx, file, key)
	if err != nil {
		return DocumentReuploadResult{}, fmt.Errorf("%w: upload replacement document: %w", ErrDocumentStorageFailure, err)
	}

	tag, err := s.db.Exec(ctx, `UPDATE employee_documents
 SET s3_url=$1, file_name=$2, verification_status='PENDING', verified_by=NULL, verified_at=NULL, rejection_note=NULL
 WHERE id=$3 AND employee_id=$4 AND verification_status='REJECTED'`, newURL, fileName, storedID, employeeID)
	if err != nil {
		return DocumentReuploadResult{}, s.cleanupReplacement(ctx, newURL, fmt.Errorf("save replacement document: %w", err))
	}
	if tag.RowsAffected() == 0 {
		return DocumentReuploadResult{}, s.cleanupReplacement(ctx, newURL, ErrDocumentAlreadySubmitted)
	}
	return DocumentReuploadResult{ID: storedID, S3URL: newURL, VerificationStatus: "PENDING"}, nil
}

func (s *DocumentService) cleanupReplacement(ctx context.Context, newURL string, cause error) error {
	if err := s.storage.Delete(ctx, newURL); err != nil {
		return errors.Join(cause, fmt.Errorf("%w: clean up replacement document: %w", ErrDocumentStorageFailure, err))
	}
	return cause
}
