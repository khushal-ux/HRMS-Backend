package middleware

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/wil/hrms/pkg/utils"
)

// AppError describes an expected application error and its HTTP response status.
type AppError struct {
	Code       int
	Message    string
	HTTPStatus int
}

// Error implements the error interface.
func (e *AppError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// ErrorHandler converts errors attached to a Gin context into consistent JSON responses.
func ErrorHandler(logger *zap.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()

		if len(c.Errors) == 0 {
			return
		}

		err := c.Errors.Last().Err
		appErr := &AppError{
			Code:       http.StatusInternalServerError,
			Message:    "Internal server error",
			HTTPStatus: http.StatusInternalServerError,
		}
		if errors.As(err, &appErr) {
			if appErr.HTTPStatus < http.StatusBadRequest || appErr.HTTPStatus > 599 {
				appErr.HTTPStatus = http.StatusInternalServerError
			}
			if appErr.Message == "" {
				appErr.Message = http.StatusText(appErr.HTTPStatus)
			}
		} else {
			appErr.Code = http.StatusInternalServerError
			appErr.HTTPStatus = http.StatusInternalServerError
			appErr.Message = "Internal server error"
		}

		fields := []zap.Field{
			zap.Error(err),
			zap.Int("status", appErr.HTTPStatus),
			zap.String("path", c.Request.URL.Path),
			zap.String("method", c.Request.Method),
		}
		if appErr.HTTPStatus >= http.StatusInternalServerError {
			logger.Error("request failed", fields...)
		} else {
			logger.Warn("request rejected", fields...)
		}
		if !c.Writer.Written() {
			utils.AbortWithError(c, appErr.HTTPStatus, appErr.Code, appErr.Message)
		}
	}
}
