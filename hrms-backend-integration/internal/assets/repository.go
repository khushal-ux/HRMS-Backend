package assets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrAssignmentNotFound = errors.New("asset assignment not found")
var ErrAlreadyAcknowledged = errors.New("asset is not pending acknowledgement")

type AssetViewDTO struct {
	AssignmentID          string    `json:"assignment_id"`
	AssetCode             string    `json:"asset_code"`
	AssetType             string    `json:"asset_type"`
	AssetName             string    `json:"asset_name"`
	AssignedOn            time.Time `json:"assigned_on"`
	AcknowledgementStatus string    `json:"acknowledgement_status"`
	ConditionAtAssignment string    `json:"condition_at_assignment"`
}

type AssetInventoryViewDTO struct {
	ID         string  `json:"id"`
	AssetCode  string  `json:"assetCode"`
	AssetType  string  `json:"assetType"`
	AssetName  string  `json:"assetName"`
	Status     string  `json:"status"`
	AssignedTo *string `json:"assignedTo,omitempty"`
}

func (r *Repository) ListAll(ctx context.Context) ([]AssetInventoryViewDTO, error) {
	rows, err := r.db.Query(ctx, `
		SELECT ai.id::text, ai.asset_code, ai.asset_type, ai.asset_name,
		       CASE WHEN aa.id IS NOT NULL AND aa.is_active THEN 'Assigned' ELSE 'Available' END AS status,
		       e.employee_code
		FROM asset_inventory ai
		LEFT JOIN asset_assignments aa ON aa.asset_id = ai.id AND aa.is_active = true
		LEFT JOIN employees e ON e.id = aa.employee_id
		ORDER BY ai.asset_code`)
	if err != nil {
		return nil, fmt.Errorf("query all assets: %w", err)
	}
	defer rows.Close()
	items := make([]AssetInventoryViewDTO, 0)
	for rows.Next() {
		var item AssetInventoryViewDTO
		var assignedTo *string
		if err := rows.Scan(&item.ID, &item.AssetCode, &item.AssetType, &item.AssetName, &item.Status, &assignedTo); err != nil {
			return nil, fmt.Errorf("scan asset inventory: %w", err)
		}
		item.AssignedTo = assignedTo
		items = append(items, item)
	}
	return items, rows.Err()
}

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

func (r *Repository) ListForEmployee(ctx context.Context, employeeID string) ([]AssetViewDTO, error) {
	rows, err := r.db.Query(ctx, `SELECT aa.id, ai.asset_code, ai.asset_type, ai.asset_name, aa.assigned_on, aa.acknowledgement_status, aa.condition_at_assignment
 FROM asset_assignments aa JOIN asset_inventory ai ON ai.id=aa.asset_id
 WHERE aa.employee_id=$1 AND aa.is_active=true ORDER BY aa.assigned_on DESC`, employeeID)
	if err != nil {
		return nil, fmt.Errorf("query employee assets: %w", err)
	}
	defer rows.Close()
	items := make([]AssetViewDTO, 0)
	for rows.Next() {
		var item AssetViewDTO
		if err := rows.Scan(&item.AssignmentID, &item.AssetCode, &item.AssetType, &item.AssetName, &item.AssignedOn, &item.AcknowledgementStatus, &item.ConditionAtAssignment); err != nil {
			return nil, fmt.Errorf("scan employee asset: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate employee assets: %w", err)
	}
	return items, nil
}

// Owner returns the employee id for the assignment; it is used by the ownership guard.
func (r *Repository) Owner(ctx context.Context, assignmentID string) (string, error) {
	var employeeID string
	err := r.db.QueryRow(ctx, `SELECT employee_id FROM asset_assignments WHERE id=$1`, assignmentID).Scan(&employeeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrAssignmentNotFound
	}
	if err != nil {
		return "", fmt.Errorf("lookup asset assignment owner: %w", err)
	}
	return employeeID, nil
}

// Acknowledge changes a pending assignment, invalidates its completion cache, and
// queues an EventAssetAcknowledged PostgreSQL notification in one transaction.
func (r *Repository) Acknowledge(ctx context.Context, assignmentID, employeeID string) error {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin asset acknowledgement: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var status string
	err = tx.QueryRow(ctx, `SELECT acknowledgement_status FROM asset_assignments WHERE id=$1 AND employee_id=$2 FOR UPDATE`, assignmentID, employeeID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAssignmentNotFound
	}
	if err != nil {
		return fmt.Errorf("read asset acknowledgement status: %w", err)
	}
	if status != "PENDING" {
		return ErrAlreadyAcknowledged
	}
	tag, err := tx.Exec(ctx, `UPDATE asset_assignments SET acknowledgement_status='ACKNOWLEDGED', acknowledged_at=NOW() WHERE id=$1 AND employee_id=$2 AND acknowledgement_status='PENDING'`, assignmentID, employeeID)
	if err != nil {
		return fmt.Errorf("update asset acknowledgement: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrAlreadyAcknowledged
	}
	payload, err := json.Marshal(map[string]string{"event": EventAssetAcknowledged, "employee_id": employeeID, "assignment_id": assignmentID})
	if err != nil {
		return fmt.Errorf("encode asset acknowledgement event: %w", err)
	}
	if _, err := tx.Exec(ctx, `SELECT pg_notify('hrms_events', $1)`, string(payload)); err != nil {
		return fmt.Errorf("dispatch asset acknowledgement event: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit asset acknowledgement: %w", err)
	}
	return nil
}
