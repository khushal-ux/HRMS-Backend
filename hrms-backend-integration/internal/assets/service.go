package assets

import "context"

const EventAssetAcknowledged = "EventAssetAcknowledged"

type Service struct{ repo *Repository }

func NewService(repo *Repository) *Service { return &Service{repo: repo} }
func (s *Service) List(ctx context.Context, employeeID string) ([]AssetViewDTO, error) {
	return s.repo.ListForEmployee(ctx, employeeID)
}
func (s *Service) ListAll(ctx context.Context) ([]AssetInventoryViewDTO, error) {
	return s.repo.ListAll(ctx)
}
func (s *Service) Owner(ctx context.Context, assignmentID string) (string, error) {
	return s.repo.Owner(ctx, assignmentID)
}
func (s *Service) Acknowledge(ctx context.Context, assignmentID, employeeID string) error {
	return s.repo.Acknowledge(ctx, assignmentID, employeeID)
}
