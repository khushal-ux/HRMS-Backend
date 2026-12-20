package assets

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type FullAssetDTO struct {
	ID                   string            `json:"id"`
	AssetTag             string            `json:"assetTag"`
	Name                 string            `json:"name"`
	Category             string            `json:"category"`
	Brand                string            `json:"brand"`
	Model                string            `json:"model"`
	SerialNumber         string            `json:"serialNumber"`
	PurchaseDate         string            `json:"purchaseDate"`
	PurchaseCost         float64           `json:"purchaseCost"`
	WarrantyUntil        string            `json:"warrantyUntil"`
	Condition            string            `json:"condition"`
	Status               string            `json:"status"`
	AssignedToEmployeeID *string           `json:"assignedToEmployeeId"`
	AssignedDate         *string           `json:"assignedDate"`
	AssignmentCondition  *string           `json:"assignmentCondition,omitempty"`
	AssignmentNotes      string            `json:"assignmentNotes,omitempty"`
	Notes                string            `json:"notes"`
	History              []json.RawMessage `json:"history"`
}

type MaintenanceLogDTO struct {
	ID              string `json:"id"`
	AssetID         string `json:"assetId"`
	MaintenanceType string `json:"maintenanceType"`
	Description     string `json:"description"`
	SentForRepairAt string `json:"sentForRepairAt"`
	Vendor          string `json:"vendor"`
	Status          string `json:"status"`
	CreatedAt       string `json:"createdAt"`
	UpdatedAt       string `json:"updatedAt"`
}

func (h *Handler) RegisterExtraRoutes(router gin.IRoutes, db *pgxpool.Pool) {
	router.GET("/assets/:id", h.GetAssetByID(db))
	router.POST("/assets", h.CreateAsset(db))
	router.PUT("/assets/:id", h.UpdateAsset(db))
	router.DELETE("/assets/:id", h.DeleteAsset(db))
	router.POST("/assets/:id/assign", h.AssignAsset(db))
	router.POST("/assets/:id/return", h.ReturnAsset(db))
	router.PATCH("/assets/:id/status", h.TransitionStatus(db))
	router.GET("/assets/:id/maintenance", h.ListMaintenance(db))
	router.POST("/assets/:id/maintenance", h.CreateMaintenance(db))
	router.PATCH("/assets/:id/maintenance/:logId", h.UpdateMaintenance(db))
}

func (h *Handler) GetAssetByID(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := claimsFrom(c); !ok {
			unauthorized(c)
			return
		}
		asset, err := fetchFullAsset(c.Request.Context(), db, c.Param("id"))
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40402, Message: "Asset not found"})
			return
		}
		if err != nil {
			internalError(c)
			return
		}
		c.JSON(http.StatusOK, asset)
	}
}

func (h *Handler) CreateAsset(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := claimsFrom(c); !ok {
			unauthorized(c)
			return
		}
		var req struct {
			AssetTag      string  `json:"assetTag" binding:"required"`
			Name          string  `json:"name" binding:"required"`
			Category      string  `json:"category" binding:"required"`
			Brand         string  `json:"brand"`
			Model         string  `json:"model"`
			SerialNumber  string  `json:"serialNumber"`
			PurchaseDate  string  `json:"purchaseDate"`
			PurchaseCost  float64 `json:"purchaseCost"`
			WarrantyUntil string  `json:"warrantyUntil"`
			Condition     string  `json:"condition"`
			Status        string  `json:"status"`
			Notes         string  `json:"notes"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, StandardResponse{Code: 40001, Message: "Invalid asset payload"})
			return
		}
		id := uuid.NewString()
		status := strings.TrimSpace(req.Status)
		if status == "" {
			status = "Available"
		}
		condition := strings.TrimSpace(req.Condition)
		if condition == "" {
			condition = "New"
		}
		historyEntry, _ := json.Marshal([]map[string]any{{
			"id":         uuid.NewString(),
			"action":     "Added",
			"date":       time.Now().Format("2006-01-02"),
			"employeeId": nil,
			"by":         "Admin",
		}})

		_, err := db.Exec(c.Request.Context(), `
			INSERT INTO asset_inventory (
				id, asset_code, asset_type, asset_name, brand, model, serial_number,
				purchase_date, purchase_cost, warranty_until, condition, status, notes, history
			) VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8,'')::date, $9, NULLIF($10,'')::date, $11, $12, $13, $14::jsonb)`,
			id, req.AssetTag, req.Category, req.Name, req.Brand, req.Model, req.SerialNumber,
			req.PurchaseDate, req.PurchaseCost, req.WarrantyUntil, condition, status, req.Notes, string(historyEntry),
		)
		if err != nil {
			c.JSON(http.StatusBadRequest, StandardResponse{Code: 40002, Message: "Could not create asset (duplicate tag or invalid fields)"})
			return
		}
		asset, err := fetchFullAsset(c.Request.Context(), db, id)
		if err != nil {
			internalError(c)
			return
		}
		c.JSON(http.StatusCreated, asset)
	}
}

func (h *Handler) UpdateAsset(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := claimsFrom(c); !ok {
			unauthorized(c)
			return
		}
		var req struct {
			AssetTag      string  `json:"assetTag" binding:"required"`
			Name          string  `json:"name" binding:"required"`
			Category      string  `json:"category" binding:"required"`
			Brand         string  `json:"brand"`
			Model         string  `json:"model"`
			SerialNumber  string  `json:"serialNumber"`
			PurchaseDate  string  `json:"purchaseDate"`
			PurchaseCost  float64 `json:"purchaseCost"`
			WarrantyUntil string  `json:"warrantyUntil"`
			Condition     string  `json:"condition"`
			Status        string  `json:"status"`
			Notes         string  `json:"notes"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, StandardResponse{Code: 40001, Message: "Invalid asset payload"})
			return
		}
		tag, err := db.Exec(c.Request.Context(), `
			UPDATE asset_inventory
			SET asset_code = $1, asset_type = $2, asset_name = $3, brand = $4, model = $5,
			    serial_number = $6, purchase_date = NULLIF($7,'')::date, purchase_cost = $8,
			    warranty_until = NULLIF($9,'')::date, condition = COALESCE(NULLIF($10,''), condition),
			    status = COALESCE(NULLIF($11,''), status), notes = $12, updated_at = NOW()
			WHERE id = $13`,
			req.AssetTag, req.Category, req.Name, req.Brand, req.Model, req.SerialNumber,
			req.PurchaseDate, req.PurchaseCost, req.WarrantyUntil, req.Condition, req.Status, req.Notes, c.Param("id"),
		)
		if err != nil {
			internalError(c)
			return
		}
		if tag.RowsAffected() == 0 {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40402, Message: "Asset not found"})
			return
		}
		asset, err := fetchFullAsset(c.Request.Context(), db, c.Param("id"))
		if err != nil {
			internalError(c)
			return
		}
		c.JSON(http.StatusOK, asset)
	}
}

func (h *Handler) DeleteAsset(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := claimsFrom(c); !ok {
			unauthorized(c)
			return
		}
		tag, err := db.Exec(c.Request.Context(), `DELETE FROM asset_inventory WHERE id = $1`, c.Param("id"))
		if err != nil {
			c.JSON(http.StatusConflict, StandardResponse{Code: 40902, Message: "Cannot delete asset with active assignments"})
			return
		}
		if tag.RowsAffected() == 0 {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40402, Message: "Asset not found"})
			return
		}
		c.Status(http.StatusNoContent)
	}
}

func (h *Handler) AssignAsset(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := claimsFrom(c); !ok {
			unauthorized(c)
			return
		}
		var req struct {
			EmployeeID   string `json:"employeeId" binding:"required"`
			AssignedDate string `json:"assignedDate"`
			Condition    string `json:"condition"`
			Notes        string `json:"notes"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, StandardResponse{Code: 40001, Message: "Invalid assignment payload"})
			return
		}
		ctx := c.Request.Context()
		var empUUID string
		err := db.QueryRow(ctx, `SELECT id::text FROM employees WHERE id::text = $1 OR employee_code = $1 LIMIT 1`, req.EmployeeID).Scan(&empUUID)
		if err != nil {
			c.JSON(http.StatusBadRequest, StandardResponse{Code: 40002, Message: "Target employee not found"})
			return
		}
		tx, err := db.BeginTx(ctx, pgx.TxOptions{})
		if err != nil {
			internalError(c)
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()

		_, _ = tx.Exec(ctx, `UPDATE asset_assignments SET is_active = false WHERE asset_id = $1 AND is_active = true`, c.Param("id"))
		assignedOn := time.Now().UTC()
		if req.AssignedDate != "" {
			if parsed, err := time.Parse("2006-01-02", req.AssignedDate); err == nil {
				assignedOn = parsed
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO asset_assignments (id, employee_id, asset_id, assigned_on, acknowledgement_status, condition_at_assignment, is_active)
			VALUES ($1, $2, $3, $4, 'PENDING', $5, true)`,
			uuid.NewString(), empUUID, c.Param("id"), assignedOn, req.Condition,
		); err != nil {
			internalError(c)
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE asset_inventory SET status = 'Assigned', updated_at = NOW() WHERE id = $1`, c.Param("id")); err != nil {
			internalError(c)
			return
		}
		if err := tx.Commit(ctx); err != nil {
			internalError(c)
			return
		}
		asset, err := fetchFullAsset(ctx, db, c.Param("id"))
		if err != nil {
			internalError(c)
			return
		}
		c.JSON(http.StatusOK, asset)
	}
}

func (h *Handler) ReturnAsset(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := claimsFrom(c); !ok {
			unauthorized(c)
			return
		}
		var req struct {
			Status string `json:"status"`
		}
		_ = c.ShouldBindJSON(&req)
		nextStatus := strings.TrimSpace(req.Status)
		if nextStatus == "" {
			nextStatus = "Available"
		}
		ctx := c.Request.Context()
		_, _ = db.Exec(ctx, `UPDATE asset_assignments SET is_active = false WHERE asset_id = $1 AND is_active = true`, c.Param("id"))
		tag, err := db.Exec(ctx, `UPDATE asset_inventory SET status = $1, updated_at = NOW() WHERE id = $2`, nextStatus, c.Param("id"))
		if err != nil {
			internalError(c)
			return
		}
		if tag.RowsAffected() == 0 {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40402, Message: "Asset not found"})
			return
		}
		asset, err := fetchFullAsset(ctx, db, c.Param("id"))
		if err != nil {
			internalError(c)
			return
		}
		c.JSON(http.StatusOK, asset)
	}
}

func (h *Handler) TransitionStatus(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := claimsFrom(c); !ok {
			unauthorized(c)
			return
		}
		var req struct {
			Status string `json:"status" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, StandardResponse{Code: 40001, Message: "Status is required"})
			return
		}
		ctx := c.Request.Context()
		_, _ = db.Exec(ctx, `UPDATE asset_assignments SET is_active = false WHERE asset_id = $1 AND is_active = true`, c.Param("id"))
		tag, err := db.Exec(ctx, `UPDATE asset_inventory SET status = $1, updated_at = NOW() WHERE id = $2`, req.Status, c.Param("id"))
		if err != nil {
			internalError(c)
			return
		}
		if tag.RowsAffected() == 0 {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40402, Message: "Asset not found"})
			return
		}
		asset, err := fetchFullAsset(ctx, db, c.Param("id"))
		if err != nil {
			internalError(c)
			return
		}
		c.JSON(http.StatusOK, asset)
	}
}

func (h *Handler) ListMaintenance(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := claimsFrom(c); !ok {
			unauthorized(c)
			return
		}
		rows, err := db.Query(c.Request.Context(), `
			SELECT id::text, asset_id::text, maintenance_type, description,
			       to_char(sent_for_repair_at, 'YYYY-MM-DD'), vendor, status,
			       to_char(created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			       to_char(updated_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')
			FROM asset_maintenance_logs
			WHERE asset_id = $1
			ORDER BY created_at DESC`, c.Param("id"))
		if err != nil {
			internalError(c)
			return
		}
		defer rows.Close()
		logs := make([]MaintenanceLogDTO, 0)
		for rows.Next() {
			var item MaintenanceLogDTO
			if err := rows.Scan(&item.ID, &item.AssetID, &item.MaintenanceType, &item.Description, &item.SentForRepairAt, &item.Vendor, &item.Status, &item.CreatedAt, &item.UpdatedAt); err != nil {
				internalError(c)
				return
			}
			logs = append(logs, item)
		}
		c.JSON(http.StatusOK, logs)
	}
}

func (h *Handler) CreateMaintenance(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := claimsFrom(c); !ok {
			unauthorized(c)
			return
		}
		var req struct {
			MaintenanceType string `json:"maintenanceType" binding:"required"`
			Description     string `json:"description"`
			SentForRepairAt string `json:"sentForRepairAt" binding:"required"`
			Vendor          string `json:"vendor"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, StandardResponse{Code: 40001, Message: "Invalid maintenance log"})
			return
		}
		ctx := c.Request.Context()
		var item MaintenanceLogDTO
		err := db.QueryRow(ctx, `
			INSERT INTO asset_maintenance_logs (asset_id, maintenance_type, description, sent_for_repair_at, vendor, status)
			VALUES ($1, $2, $3, $4::date, $5, 'IN_PROGRESS')
			RETURNING id::text, asset_id::text, maintenance_type, description,
			          to_char(sent_for_repair_at, 'YYYY-MM-DD'), vendor, status,
			          to_char(created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			          to_char(updated_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
			c.Param("id"), req.MaintenanceType, req.Description, req.SentForRepairAt, req.Vendor,
		).Scan(&item.ID, &item.AssetID, &item.MaintenanceType, &item.Description, &item.SentForRepairAt, &item.Vendor, &item.Status, &item.CreatedAt, &item.UpdatedAt)
		if err != nil {
			internalError(c)
			return
		}
		_, _ = db.Exec(ctx, `UPDATE asset_inventory SET status = 'Under Repair', updated_at = NOW() WHERE id = $1`, c.Param("id"))
		c.JSON(http.StatusCreated, item)
	}
}

func (h *Handler) UpdateMaintenance(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, ok := claimsFrom(c); !ok {
			unauthorized(c)
			return
		}
		var req struct {
			Status string `json:"status" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, StandardResponse{Code: 40001, Message: "Status is required"})
			return
		}
		ctx := c.Request.Context()
		var item MaintenanceLogDTO
		err := db.QueryRow(ctx, `
			UPDATE asset_maintenance_logs
			SET status = $1, updated_at = NOW()
			WHERE id = $2 AND asset_id = $3
			RETURNING id::text, asset_id::text, maintenance_type, description,
			          to_char(sent_for_repair_at, 'YYYY-MM-DD'), vendor, status,
			          to_char(created_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			          to_char(updated_at, 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`,
			req.Status, c.Param("logId"), c.Param("id"),
		).Scan(&item.ID, &item.AssetID, &item.MaintenanceType, &item.Description, &item.SentForRepairAt, &item.Vendor, &item.Status, &item.CreatedAt, &item.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusNotFound, StandardResponse{Code: 40402, Message: "Maintenance log not found"})
			return
		}
		if err != nil {
			internalError(c)
			return
		}
		if req.Status == "COMPLETED" {
			_, _ = db.Exec(ctx, `UPDATE asset_inventory SET status = 'Available', updated_at = NOW() WHERE id = $1`, c.Param("id"))
		} else if req.Status == "SCRAPPED" {
			_, _ = db.Exec(ctx, `UPDATE asset_inventory SET status = 'Retired', updated_at = NOW() WHERE id = $1`, c.Param("id"))
		}
		c.JSON(http.StatusOK, item)
	}
}

func fetchFullAsset(ctx context.Context, db *pgxpool.Pool, id string) (FullAssetDTO, error) {
	var item FullAssetDTO
	var purchaseDate, warrantyUntil, assignedTo, assignedDate, assignCond sql.NullString
	var historyRaw []byte
	err := db.QueryRow(ctx, `
		SELECT ai.id::text, ai.asset_code, ai.asset_name, ai.asset_type,
		       ai.brand, ai.model, COALESCE(NULLIF(ai.serial_number,''), ai.asset_code),
		       to_char(ai.purchase_date, 'YYYY-MM-DD'), ai.purchase_cost,
		       to_char(ai.warranty_until, 'YYYY-MM-DD'), ai.condition, ai.status,
		       COALESCE(e.employee_code, aa.employee_id::text),
		       to_char(aa.assigned_on, 'YYYY-MM-DD'),
		       NULLIF(aa.condition_at_assignment, ''),
		       ai.notes, ai.history
		FROM asset_inventory ai
		LEFT JOIN asset_assignments aa ON aa.asset_id = ai.id AND aa.is_active = true
		LEFT JOIN employees e ON e.id = aa.employee_id
		WHERE ai.id = $1`, id,
	).Scan(
		&item.ID, &item.AssetTag, &item.Name, &item.Category,
		&item.Brand, &item.Model, &item.SerialNumber,
		&purchaseDate, &item.PurchaseCost, &warrantyUntil, &item.Condition, &item.Status,
		&assignedTo, &assignedDate, &assignCond, &item.Notes, &historyRaw,
	)
	if err != nil {
		return FullAssetDTO{}, err
	}
	item.PurchaseDate = purchaseDate.String
	item.WarrantyUntil = warrantyUntil.String
	if assignedTo.Valid {
		item.AssignedToEmployeeID = &assignedTo.String
	}
	if assignedDate.Valid {
		item.AssignedDate = &assignedDate.String
	}
	if assignCond.Valid {
		item.AssignmentCondition = &assignCond.String
	}
	item.History = []json.RawMessage{}
	if len(historyRaw) > 0 {
		_ = json.Unmarshal(historyRaw, &item.History)
	}
	return item, nil
}
