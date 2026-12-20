package utils

import "github.com/gin-gonic/gin"

// AbortWithError writes a consistent JSON error response and stops the Gin handler chain.
func AbortWithError(c *gin.Context, httpStatus, code int, message string) {
	c.AbortWithStatusJSON(httpStatus, gin.H{
		"code":    code,
		"message": message,
	})
}
