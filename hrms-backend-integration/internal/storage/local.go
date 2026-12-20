package storage

import (
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
)

// LocalStorage saves uploaded receipts and documents to a local directory when S3 is not configured.
type LocalStorage struct {
	baseDir   string
	urlPrefix string
}

func NewLocalStorage(baseDir, urlPrefix string) (*LocalStorage, error) {
	if strings.TrimSpace(baseDir) == "" {
		baseDir = "./uploads"
	}
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return nil, fmt.Errorf("create uploads directory: %w", err)
	}
	if urlPrefix == "" {
		urlPrefix = "/api/uploads"
	}
	return &LocalStorage{
		baseDir:   baseDir,
		urlPrefix: strings.TrimRight(urlPrefix, "/"),
	}, nil
}

func (l *LocalStorage) Upload(_ context.Context, file multipart.File, key string) (string, error) {
	cleanKey := filepath.Clean(strings.TrimLeft(key, "/"))
	if strings.HasPrefix(cleanKey, "..") {
		return "", fmt.Errorf("invalid storage key")
	}
	dest := filepath.Join(l.baseDir, cleanKey)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", fmt.Errorf("create upload subdirectory: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("rewind uploaded file: %w", err)
	}
	out, err := os.Create(dest)
	if err != nil {
		return "", fmt.Errorf("create uploaded file: %w", err)
	}
	defer out.Close()

	if _, err := io.Copy(out, file); err != nil {
		return "", fmt.Errorf("write uploaded file: %w", err)
	}
	return l.urlPrefix + "/" + filepath.ToSlash(cleanKey), nil
}

func (l *LocalStorage) Delete(_ context.Context, objectURL string) error {
	clean := strings.TrimPrefix(objectURL, l.urlPrefix+"/")
	clean = filepath.Clean(strings.TrimLeft(clean, "/"))
	if clean == "." || strings.HasPrefix(clean, "..") {
		return nil
	}
	err := os.Remove(filepath.Join(l.baseDir, clean))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
