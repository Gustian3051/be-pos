package auth

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/pos/backend/internal/platform/httpx"
)

func RequireAuth(tokens *TokenManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		header := c.GetHeader("Authorization")
		parts := strings.SplitN(header, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			httpx.Fail(c, http.StatusUnauthorized, "unauthorized", "token autentikasi diperlukan")
			return
		}
		claims, err := tokens.Parse(parts[1])
		if err != nil {
			httpx.Fail(c, http.StatusUnauthorized, "invalid_token", "token tidak valid atau kedaluwarsa")
			return
		}
		claims, err = tokens.ResolveActiveSession(c.Request.Context(), claims)
		if errors.Is(err, ErrInactiveSession) {
			httpx.Fail(c, http.StatusUnauthorized, "inactive_session", "akun atau komputer kasir sudah tidak aktif; silakan masuk kembali")
			return
		}
		if err != nil {
			httpx.Fail(c, http.StatusServiceUnavailable, "session_check_failed", "sesi belum dapat diverifikasi; coba kembali")
			return
		}
		c.Set("user_id", claims.Subject)
		c.Set("store_id", claims.StoreID)
		c.Set("device_id", claims.DeviceID)
		c.Set("role", claims.Role)
		c.Set("permissions", claims.Permissions)
		c.Next()
	}
}

func RequirePermission(required string) gin.HandlerFunc {
	return func(c *gin.Context) {
		permissions, _ := c.Get("permissions")
		list, _ := permissions.([]string)
		if HasPermission(list, required) {
			c.Next()
			return
		}
		httpx.Fail(c, http.StatusForbidden, "forbidden", "anda tidak memiliki izin untuk tindakan ini")
	}
}

func RequireRole(required string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetString("role") == required {
			c.Next()
			return
		}
		httpx.Fail(c, http.StatusForbidden, "forbidden", "tindakan ini hanya dapat dilakukan pemilik toko")
	}
}

func HasPermission(permissions []string, required string) bool {
	for _, permission := range permissions {
		if permission == "*" || permission == required || strings.HasSuffix(permission, ".*") && strings.HasPrefix(required, strings.TrimSuffix(permission, "*")) {
			return true
		}
	}
	return false
}
