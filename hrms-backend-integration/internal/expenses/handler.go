// Package expenses contains HTTP handlers for expense management.
package expenses

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"golang.org/x/time/rate"
)

type StandardResponse struct {
	Code    int        `json:"code"`
	Message string     `json:"message"`
	Data    any        `json:"data"`
	Meta    *ClaimMeta `json:"meta,omitempty"`
}
type CreateExpenseRequest struct {
	CategoryID      string  `json:"category_id" binding:"required,uuid" validate:"required"`
	Title           string  `json:"title" binding:"required" validate:"required"`
	ExpenseDate     string  `json:"expense_date" binding:"required" validate:"required,datetime=2006-01-02"`
	Currency        string  `json:"currency" binding:"omitempty,len=3" validate:"omitempty,oneof=INR USD EUR GBP"`
	AmountOriginal  float64 `json:"amount_original" binding:"required,gt=0" validate:"required,gt=0"`
	ExchangeRate    float64 `json:"exchange_rate"`
	exchangeRateSet bool
	Comment         string `json:"comment"`
	ReceiptURL      string `json:"receipt_url"`
}

func (r *CreateExpenseRequest) UnmarshalJSON(data []byte) error {
	type requestAlias CreateExpenseRequest
	var decoded requestAlias
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	_, decoded.exchangeRateSet = fields["exchange_rate"]
	*r = CreateExpenseRequest(decoded)
	return nil
}

type UpdateExpenseRequest CreateExpenseRequest
type ClaimRequest struct {
	ExpenseIDs []uuid.UUID `json:"expense_ids" binding:"required,min=1,dive,required" validate:"required,min=1"`
}
type Claims struct{ EmployeeID string }
type Handler struct {
	service         *Service
	validate        *validator.Validate
	limiterMu       sync.Mutex
	receiptLimiters map[string]*rate.Limiter
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service, validate: validator.New(), receiptLimiters: make(map[string]*rate.Limiter)}
}
func (h *Handler) RegisterRoutes(r gin.IRoutes) {
	r.POST("/expenses", h.Create)
	r.GET("/expenses", h.List)
	r.GET("/expenses/categories", h.Categories)
	r.PUT("/expenses/:id", h.Update)
	r.DELETE("/expenses/:id", h.Delete)
	r.POST("/expenses/receipts/upload", h.ReceiptRateLimit(), h.UploadReceipt)
	r.POST("/expenses/claims", h.SubmitClaim)
	r.GET("/expenses/claims", h.GetClaims)
}

const maxReceiptRequestBytes = 10 << 20

func (h *Handler) UploadReceipt(c *gin.Context) {
	claims, ok := claimsFrom(c)
	if !ok {
		unauthorized(c)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxReceiptRequestBytes)
	if err := c.Request.ParseMultipartForm(maxReceiptRequestBytes); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, StandardResponse{Code: 41301, Message: "Receipt request exceeds 10 MiB"})
		} else {
			badRequest(c)
		}
		return
	}
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	category := c.PostForm("doc_category")
	if strings.TrimSpace(category) == "" {
		badRequest(c)
		return
	}
	file, _, err := c.Request.FormFile("file")
	if err != nil {
		badRequest(c)
		return
	}
	defer file.Close()
	receipt, err := h.service.UploadReceipt(c.Request.Context(), claims.EmployeeID, category, file)
	switch {
	case errors.Is(err, ErrInvalidDocumentCategory):
		badRequest(c)
	case errors.Is(err, ErrStorageUnavailable):
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, StandardResponse{Code: 50301, Message: "Receipt storage is not configured"})
	case err != nil:
		c.AbortWithStatusJSON(http.StatusBadGateway, StandardResponse{Code: 50201, Message: "Unable to upload receipt"})
	default:
		c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Receipt uploaded successfully", Data: receipt})
	}
}

func (h *Handler) ReceiptRateLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, ok := claimsFrom(c)
		if !ok {
			unauthorized(c)
			return
		}
		h.limiterMu.Lock()
		limiter := h.receiptLimiters[claims.EmployeeID]
		if limiter == nil {
			limiter = rate.NewLimiter(rate.Every(12*time.Second), 5)
			h.receiptLimiters[claims.EmployeeID] = limiter
		}
		h.limiterMu.Unlock()
		if !limiter.Allow() {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, StandardResponse{Code: 42901, Message: "Receipt upload rate limit exceeded"})
			return
		}
		c.Next()
	}
}

func (h *Handler) SubmitClaim(c *gin.Context) {
	claims, ok := claimsFrom(c)
	if !ok {
		unauthorized(c)
		return
	}
	var req ClaimRequest
	if err := c.ShouldBindJSON(&req); err != nil || h.validate.Struct(req) != nil {
		badRequest(c)
		return
	}
	claim, err := h.service.SubmitClaim(c.Request.Context(), claims.EmployeeID, req.ExpenseIDs)
	switch {
	case errors.Is(err, ErrInvalidClaim):
		badRequest(c)
	case errors.Is(err, ErrExpenseNotFound), errors.Is(err, ErrOwnership):
		c.AbortWithStatusJSON(http.StatusNotFound, StandardResponse{Code: 40402, Message: "One or more expenses were not found"})
	case errors.Is(err, ErrNotDraft):
		c.AbortWithStatusJSON(http.StatusConflict, StandardResponse{Code: 40902, Message: "All expenses must be in DRAFT status"})
	case err != nil:
		failure(c)
	default:
		c.JSON(http.StatusCreated, StandardResponse{Code: 0, Message: "Expense claim submitted", Data: claim})
	}
}

func (h *Handler) GetClaims(c *gin.Context) {
	claims, ok := claimsFrom(c)
	if !ok {
		unauthorized(c)
		return
	}
	page, err := paginationValue(c.Query("page"), 1)
	if err != nil || page < 1 {
		badClaimPagination(c)
		return
	}
	limit, err := paginationValue(c.Query("limit"), 20)
	if err != nil || limit < 1 || limit > 100 {
		badClaimPagination(c)
		return
	}
	items, total, err := h.service.ListClaims(c.Request.Context(), claims.EmployeeID, page, limit)
	if err != nil {
		failure(c)
		return
	}
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: items, Meta: &ClaimMeta{Page: page, Total: total, Limit: limit}})
}

func paginationValue(raw string, fallback int) (int, error) {
	if raw == "" {
		return fallback, nil
	}
	return strconv.Atoi(raw)
}

func (h *Handler) Create(c *gin.Context) {
	claims, ok := claimsFrom(c)
	if !ok {
		unauthorized(c)
		return
	}
	var req CreateExpenseRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		badRequest(c)
		return
	}
	if req.Currency == "" {
		req.Currency = "INR"
	}
	if h.validate.Struct(req) != nil {
		badRequest(c)
		return
	}
	req.Currency = strings.ToUpper(req.Currency)
	id, err := h.service.Create(c.Request.Context(), claims.EmployeeID, req)
	if errors.Is(err, ErrInvalidExchangeRate) {
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, StandardResponse{Code: 42201, Message: "exchange_rate must be greater than zero"})
		return
	}
	if err != nil {
		failure(c)
		return
	}
	c.JSON(http.StatusCreated, StandardResponse{Code: 0, Message: "Expense created", Data: gin.H{"id": id}})
}
func (h *Handler) List(c *gin.Context) {
	claims, ok := claimsFrom(c)
	if !ok {
		unauthorized(c)
		return
	}
	items, err := h.service.List(c.Request.Context(), claims.EmployeeID, c.Query("status"))
	if err != nil {
		failure(c)
		return
	}
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: items})
}
func (h *Handler) Categories(c *gin.Context) {
	items, err := h.service.Categories(c.Request.Context())
	if err != nil {
		failure(c)
		return
	}
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "success", Data: items})
}
func (h *Handler) Update(c *gin.Context) {
	claims, ok := claimsFrom(c)
	if !ok {
		unauthorized(c)
		return
	}
	var req UpdateExpenseRequest
	if err := c.ShouldBindJSON(&req); err != nil || h.validate.Struct(req) != nil || req.ExchangeRate <= 0 {
		badRequest(c)
		return
	}
	err := h.service.Update(c.Request.Context(), c.Param("id"), claims.EmployeeID, req)
	if respondMutationError(c, err) {
		return
	}
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Expense updated", Data: nil})
}
func (h *Handler) Delete(c *gin.Context) {
	claims, ok := claimsFrom(c)
	if !ok {
		unauthorized(c)
		return
	}
	err := h.service.Delete(c.Request.Context(), c.Param("id"), claims.EmployeeID)
	if respondMutationError(c, err) {
		return
	}
	c.JSON(http.StatusOK, StandardResponse{Code: 0, Message: "Expense deleted", Data: nil})
}

func claimsFrom(c *gin.Context) (Claims, bool) {
	v, ok := c.Get("claims")
	if !ok {
		return Claims{}, false
	}
	switch cl := v.(type) {
	case Claims:
		return cl, cl.EmployeeID != ""
	case *Claims:
		if cl != nil {
			return *cl, cl.EmployeeID != ""
		}
	case map[string]any:
		id, _ := cl["employee_id"].(string)
		return Claims{EmployeeID: id}, id != ""
	}
	return Claims{}, false
}
func validDate(v string) bool { _, err := time.Parse("2006-01-02", v); return err == nil }
func respondMutationError(c *gin.Context, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, ErrNotDraft):
		c.JSON(http.StatusConflict, StandardResponse{Code: 40901, Message: "Only draft expenses can be changed", Data: nil})
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrOwnership):
		c.JSON(http.StatusNotFound, StandardResponse{Code: 40401, Message: "Expense not found", Data: nil})
	default:
		failure(c)
	}
	return true
}
func unauthorized(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusUnauthorized, StandardResponse{Code: 40101, Message: "Authentication claims are required"})
}
func badRequest(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusBadRequest, StandardResponse{Code: 40001, Message: "Invalid expense request"})
}
func badClaimPagination(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusBadRequest, StandardResponse{Code: 40002, Message: "Invalid claim pagination parameters"})
}
func failure(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusInternalServerError, StandardResponse{Code: 50001, Message: "Unable to process expense request"})
}
