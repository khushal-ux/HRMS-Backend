package middleware

import (
	"net/http"
	"runtime/debug"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/wil/hrms/pkg/utils"
)

// Recovery logs panics and returns a generic JSON 500 response to the client.
func Recovery(logger *zap.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.Error("panic recovered",
					zap.Any("panic", recovered),
					zap.ByteString("stack", debug.Stack()),
					zap.String("path", c.Request.URL.Path),
				)
				if !c.Writer.Written() {
					utils.AbortWithError(c, http.StatusInternalServerError, http.StatusInternalServerError, "Internal server error")
				} else {
					c.Abort()
				}
			}
		}()

		c.Next()
	}
}
