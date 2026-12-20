package assets

import (
	"net/http"
	"regexp"

	"github.com/gin-gonic/gin"
)

type StandardResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}
type Claims struct{ EmployeeID string }
type Handler struct {
	service          *Service
	afterAcknowledge func(string)
}

func NewHandler(service *Service, afterAcknowledge ...func(string)) *Handler {
	h := &Handler{service: service}
	if len(afterAcknowledge) > 0 {
		h.afterAcknowledge = afterAcknowledge[0]
	}
	return h
}
func (h *Handler) RegisterRoutes(router gin.IRoutes) {
	router.GET("/onboarding/assets", h.GetAssets)
	router.PATCH("/onboarding/assets/:assignmentId/acknowledge", h.AcknowledgeAsset)
	router.GET("/assets/me", h.GetAssets)
	router.GET("/assets", h.ListAllAssets)
}

var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func (h *Handler) ListAllAssets(c *gin.Context) {
	if _, ok := claimsFrom(c); !ok {
		unauthorized(c)
		return
	}
	items, err := h.service.ListAll(c.Request.Context())
	if err != nil {
		internalError(c)
		return
	}
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: items})
}

func (h *Handler) GetAssets(c *gin.Context) {
	claims, ok := claimsFrom(c)
	if !ok {
		unauthorized(c)
		return
	}
	items, err := h.service.List(c.Request.Context(), claims.EmployeeID)
	if err != nil {
		internalError(c)
		return
	}
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: items})
}

func (h *Handler) AcknowledgeAsset(c *gin.Context) {
	claims, ok := claimsFrom(c)
	if !ok {
		unauthorized(c)
		return
	}
	assignmentID := c.Param("assignmentId")
	if !uuidPattern.MatchString(assignmentID) {
		badRequest(c)
		return
	}
	// OwnershipGuard: the assignment owner is resolved from the database and compared
	// with the employee identity from trusted request claims.
	owner, err := h.service.Owner(c.Request.Context(), assignmentID)
	if err != nil {
		if err == ErrAssignmentNotFound {
			notFound(c)
		} else {
			internalError(c)
		}
		return
	}
	if owner != claims.EmployeeID {
		notFound(c)
		return
	}
	if err := h.service.Acknowledge(c.Request.Context(), assignmentID, claims.EmployeeID); err != nil {
		switch err {
		case ErrAlreadyAcknowledged:
			conflict(c)
		case ErrAssignmentNotFound:
			notFound(c)
		default:
			internalError(c)
		}
		return
	}
	if h.afterAcknowledge != nil {
		h.afterAcknowledge(claims.EmployeeID)
	}
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Asset acknowledged", Data: gin.H{"assignment_id": assignmentID, "acknowledgement_status": "ACKNOWLEDGED"}})
}

func claimsFrom(c *gin.Context) (Claims, bool) {
	value, ok := c.Get("claims")
	if !ok {
		return Claims{}, false
	}
	switch claim := value.(type) {
	case Claims:
		return claim, claim.EmployeeID != ""
	case *Claims:
		if claim != nil {
			return *claim, claim.EmployeeID != ""
		}
	case map[string]any:
		id, _ := claim["employee_id"].(string)
		if id == "" {
			id, _ = claim["EmployeeID"].(string)
		}
		return Claims{EmployeeID: id}, id != ""
	}
	return Claims{}, false
}
func unauthorized(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusUnauthorized, StandardResponse{Code: 40101, Message: "Authentication claims are required"})
}
func badRequest(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusBadRequest, StandardResponse{Code: 40001, Message: "Invalid asset assignment ID"})
}
func notFound(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusNotFound, StandardResponse{Code: 40401, Message: "Asset assignment not found"})
}
func conflict(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusConflict, StandardResponse{Code: 40901, Message: "Asset is not pending acknowledgement"})
}
func internalError(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusInternalServerError, StandardResponse{Code: 50001, Message: "Unable to process asset request"})
}
