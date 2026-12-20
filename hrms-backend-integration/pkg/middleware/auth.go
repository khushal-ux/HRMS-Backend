package middleware

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

var (
	ErrInvalidToken = errors.New("invalid or expired token")
)

type TokenClaims struct {
	EmployeeID   string `json:"employee_id"`
	EmployeeCode string `json:"employee_code"`
	Email        string `json:"email"`
	Role         string `json:"role"`
	Exp          int64  `json:"exp"`
}

func SignToken(secret []byte, claims TokenClaims) (string, error) {
	if len(secret) == 0 {
		return "", errors.New("jwt secret is required")
	}
	if claims.Exp == 0 {
		claims.Exp = time.Now().Add(7 * 24 * time.Hour).Unix()
	}
	headerJSON, err := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	payloadJSON, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	header := base64.RawURLEncoding.EncodeToString(headerJSON)
	payload := base64.RawURLEncoding.EncodeToString(payloadJSON)
	signingInput := header + "." + payload
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signingInput))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return signingInput + "." + sig, nil
}

func ParseToken(secret []byte, token string) (TokenClaims, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return TokenClaims{}, ErrInvalidToken
	}
	signingInput := parts[0] + "." + parts[1]
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signingInput))
	expectedSig := mac.Sum(nil)
	actualSig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !hmac.Equal(expectedSig, actualSig) {
		return TokenClaims{}, ErrInvalidToken
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return TokenClaims{}, ErrInvalidToken
	}
	var claims TokenClaims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return TokenClaims{}, ErrInvalidToken
	}
	if claims.EmployeeID == "" || claims.Exp < time.Now().Unix() {
		return TokenClaims{}, ErrInvalidToken
	}
	return claims, nil
}

// Auth validates Bearer JWT tokens and populates trusted claims on the Gin context.
// If no Authorization header is provided, the request continues without claims so
// public routes work and protected handlers enforce 401 via claims checks.
func Auth(secret []byte) gin.HandlerFunc {
	return func(c *gin.Context) {
		authHeader := strings.TrimSpace(c.GetHeader("Authorization"))
		if authHeader == "" {
			c.Next()
			return
		}
		if !strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"code":    40101,
				"message": "Invalid authorization header",
			})
			return
		}
		token := strings.TrimSpace(authHeader[7:])
		claims, err := ParseToken(secret, token)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"code":    40101,
				"message": "Invalid or expired authentication token",
			})
			return
		}
		c.Set("claims", map[string]any{
			"employee_id":   claims.EmployeeID,
			"EmployeeID":    claims.EmployeeID,
			"employee_code": claims.EmployeeCode,
			"email":         claims.Email,
			"role":          claims.Role,
			"Role":          claims.Role,
		})
		c.Set("role", claims.Role)
		c.Next()
	}
}
