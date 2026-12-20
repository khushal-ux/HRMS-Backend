package expenses

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestSubmitClaimRejectsEmptyAndDuplicateIDsBeforeRepository(t *testing.T) {
	service := NewService(nil, nil)
	if _, err := service.SubmitClaim(context.Background(), "employee", nil); err != ErrInvalidClaim {
		t.Fatalf("empty IDs error=%v", err)
	}
	id := uuid.New()
	if _, err := service.SubmitClaim(context.Background(), "employee", []uuid.UUID{id, id}); err != ErrInvalidClaim {
		t.Fatalf("duplicate IDs error=%v", err)
	}
	if _, err := service.SubmitClaim(context.Background(), "employee", []uuid.UUID{uuid.Nil}); err != ErrInvalidClaim {
		t.Fatalf("zero UUID error=%v", err)
	}
}
