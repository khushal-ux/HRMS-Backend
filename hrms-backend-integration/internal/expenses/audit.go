package expenses

import (
	"log"
	"time"

	"github.com/gin-gonic/gin"
)

// AuditLogger records who attempted a sensitive expense operation and its result.
func AuditLogger(action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		c.Next()
		actor, _ := claimsFrom(c)
		log.Printf("expense audit action=%q employee_id=%q resource_id=%q method=%q status=%d duration=%s",
			action, actor.EmployeeID, c.Param("id"), c.Request.Method, c.Writer.Status(), time.Since(started))
	}
}
