package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestAuthMiddlewareSetsClaimsForValidBearerToken(t *testing.T) {
	gin.SetMode(gin.TestMode)
	secret := []byte("0123456789abcdef0123456789abcdef")

	token, err := SignToken(secret, TokenClaims{
		EmployeeID:   "10000000-0000-4000-8000-000000001001",
		EmployeeCode: "EMP-1001",
		Email:        "aarav.sharma@example.com",
		Role:         "HR Manager",
		Exp:          time.Now().Add(time.Hour).Unix(),
	})
	if err != nil {
		t.Fatalf("SignToken failed: %v", err)
	}

	router := gin.New()
	router.Use(Auth(secret))
	router.GET("/protected", func(c *gin.Context) {
		claims, exists := c.Get("claims")
		if !exists {
			c.Status(http.StatusUnauthorized)
			return
		}
		c.JSON(http.StatusOK, claims)
	})

	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	badReq := httptest.NewRequest(http.MethodGet, "/protected", nil)
	badReq.Header.Set("Authorization", "Bearer invalid.token.here")
	badRec := httptest.NewRecorder()
	router.ServeHTTP(badRec, badReq)

	if badRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad token, got %d", badRec.Code)
	}
}
