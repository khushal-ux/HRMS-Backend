package notifications

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

const EventOnboardingReminder = "EventOnboardingReminder"

type Service struct{ db *pgxpool.Pool }

func NewService(db *pgxpool.Pool) *Service { return &Service{db: db} }

// Dispatch publishes a PostgreSQL notification for the configured notification worker.
func (s *Service) Dispatch(ctx context.Context, event, targetEmployee string) error {
	payload, err := json.Marshal(map[string]string{"event": event, "employee_id": targetEmployee})
	if err != nil {
		return fmt.Errorf("encode notification event: %w", err)
	}
	if _, err := s.db.Exec(ctx, `SELECT pg_notify('hrms_events',$1)`, string(payload)); err != nil {
		return fmt.Errorf("dispatch notification event: %w", err)
	}
	return nil
}
