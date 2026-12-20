// Package leave contains the HTTP handlers for leave management.
package leave

import (
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

var ErrOwnership = errors.New("employee ownership check failed")

type Claims struct{ EmployeeID string }
type Meta struct {
	Page  int `json:"page"`
	Total int `json:"total"`
	Limit int `json:"limit"`
}
type StandardResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data"`
	Meta    *Meta  `json:"meta,omitempty"`
}

type Handler struct {
	service *Service
	rateMu  sync.Mutex
	rate    map[string]rateWindow
}
type rateWindow struct {
	start time.Time
	count int
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service, rate: make(map[string]rateWindow)}
}
func (h *Handler) RegisterRoutes(router gin.IRoutes) {
	router.POST("/leave/apply", h.Apply)
	router.DELETE("/leave/:id/cancel", h.Cancel)
	router.GET("/leave/types", h.GetTypes)
	router.GET("/leave/balance", h.GetBalance)
	router.GET("/leave/history", h.GetHistory)
	router.GET("/leave/pending", h.GetPending)
	router.GET("/leave/stats", h.GetStats)
}

func (h *Handler) GetStats(c *gin.Context) {
	claims, ok := claimsFrom(c)
	if !ok {
		unauthorized(c)
		return
	}
	data, err := h.service.GetStats(c.Request.Context(), claims.EmployeeID)
	if err != nil {
		internalError(c)
		return
	}
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: data})
}

func (h *Handler) Cancel(c *gin.Context) {
	claims, ok := claimsFrom(c)
	if !ok {
		unauthorized(c)
		return
	}
	err := h.service.Cancel(c.Request.Context(), c.Param("id"), claims.EmployeeID)
	switch {
	case errors.Is(err, ErrLeaveNotFound), errors.Is(err, ErrOwnership):
		c.AbortWithStatusJSON(http.StatusNotFound, StandardResponse{Code: 40403, Message: "Leave request not found"})
	case errors.Is(err, ErrLeaveNotPending):
		c.AbortWithStatusJSON(http.StatusConflict, StandardResponse{Code: 40902, Message: "Only pending leave requests can be cancelled"})
	case err != nil:
		c.AbortWithStatusJSON(http.StatusInternalServerError, StandardResponse{Code: 50003, Message: "Unable to cancel leave request"})
	default:
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Leave request cancelled", Data: gin.H{"id": c.Param("id"), "status": "CANCELLED"}})
	}
}

func (h *Handler) Apply(c *gin.Context) {
	claims, ok := claimsFrom(c)
	if !ok {
		unauthorized(c)
		return
	}
	if !h.allowApply(claims.EmployeeID, time.Now()) {
		c.AbortWithStatusJSON(http.StatusTooManyRequests, StandardResponse{Code: 42901, Message: "Leave application rate limit exceeded"})
		return
	}
	var req ApplyLeaveRequest
	if err := c.ShouldBindJSON(&req); err != nil || !validLeaveDate(req.FromDate) || !validLeaveDate(req.ToDate) {
		c.AbortWithStatusJSON(http.StatusBadRequest, StandardResponse{Code: 40002, Message: "Invalid leave application request"})
		return
	}
	result, err := h.service.Apply(c.Request.Context(), claims.EmployeeID, req)
	switch {
	case errors.Is(err, ErrInvalidDateRange):
		c.AbortWithStatusJSON(http.StatusBadRequest, StandardResponse{Code: 40002, Message: "Invalid leave date range or half-day selection"})
	case errors.Is(err, ErrAdvanceNotice):
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, StandardResponse{Code: 42203, Message: "advance notice required"})
	case errors.Is(err, ErrProbationLeaveRestricted):
		c.AbortWithStatusJSON(http.StatusForbidden, StandardResponse{Code: 40304, Message: "probation employees may apply for sick leave only"})
	case errors.Is(err, ErrHalfDayNotAllowed):
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, StandardResponse{Code: 42205, Message: "half-day leave is allowed for casual leave only"})
	case errors.Is(err, ErrInvalidHalfDay):
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, StandardResponse{Code: 42206, Message: "half-day session must be FIRST_HALF or SECOND_HALF and dates must match"})
	case errors.Is(err, ErrInvalidLeaveType):
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, StandardResponse{Code: 42201, Message: "Invalid or inactive leave type"})
	case errors.Is(err, ErrInsufficientBalance):
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, StandardResponse{Code: 42202, Message: "Insufficient leave balance"})
	case err != nil:
		c.AbortWithStatusJSON(http.StatusInternalServerError, StandardResponse{Code: 50002, Message: "Unable to apply leave request"})
	default:
		c.JSON(http.StatusCreated, StandardResponse{Code: 0, Message: "Leave applied successfully", Data: result})
	}
}

func (h *Handler) allowApply(employee string, now time.Time) bool {
	h.rateMu.Lock()
	defer h.rateMu.Unlock()
	w := h.rate[employee]
	if w.start.IsZero() || now.Sub(w.start) >= time.Minute {
		w = rateWindow{start: now}
	}
	if w.count >= 10 {
		h.rate[employee] = w
		return false
	}
	w.count++
	h.rate[employee] = w
	return true
}

func validLeaveDate(value string) bool { _, err := time.Parse("2006-01-02", value); return err == nil }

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
		return Claims{EmployeeID: id}, id != ""
	}
	return Claims{}, false
}
func (h *Handler) GetTypes(c *gin.Context) {
	items, err := h.service.GetAllTypes(c.Request.Context())
	if err != nil {
		internalError(c)
		return
	}
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: items})
}
func (h *Handler) GetBalance(c *gin.Context) {
	claims, ok := claimsFrom(c)
	if !ok {
		unauthorized(c)
		return
	}
	items, err := h.service.GetBalances(c.Request.Context(), claims.EmployeeID)
	if err != nil {
		internalError(c)
		return
	}
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: items})
}
func (h *Handler) GetHistory(c *gin.Context) {
	claims, ok := claimsFrom(c)
	if !ok {
		unauthorized(c)
		return
	}
	page, err := queryInt(c, "page", 1)
	if err != nil || page < 1 {
		badRequest(c)
		return
	}
	limit, err := queryInt(c, "limit", 20)
	if err != nil || limit < 1 || limit > 100 {
		badRequest(c)
		return
	}
	items, total, err := h.service.GetHistory(c.Request.Context(), claims.EmployeeID, page, limit, c.Query("type"), c.Query("status"))
	if err != nil {
		internalError(c)
		return
	}
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: items, Meta: &Meta{Page: page, Total: total, Limit: limit}})
}
func (h *Handler) GetPending(c *gin.Context) {
	claims, ok := claimsFrom(c)
	if !ok {
		unauthorized(c)
		return
	}
	// The requested identity is claim-derived so callers cannot read another employee's requests.
	items, err := h.service.GetPending(c.Request.Context(), claims.EmployeeID, claims.EmployeeID)
	if err != nil {
		internalError(c)
		return
	}
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: items})
}

func queryInt(c *gin.Context, key string, fallback int) (int, error) {
	raw := c.Query(key)
	if raw == "" {
		return fallback, nil
	}
	return strconv.Atoi(raw)
}
func unauthorized(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusUnauthorized, StandardResponse{Code: 40101, Message: "Authentication claims are required"})
}
func badRequest(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusBadRequest, StandardResponse{Code: 40001, Message: "Invalid pagination parameters"})
}
func internalError(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusInternalServerError, StandardResponse{Code: 50001, Message: "Unable to retrieve leave data"})
}
