package admin

import (
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/audit"
)

func Register(r *gin.Engine, db *pgxpool.Pool, a *audit.Logger, t *auth.TokenManager) {
	h := NewHandler(NewRepository(db), a)
	g := r.Group("/api/v1/admin")
	g.Use(auth.RequireAuth(t))
	g.GET("/roles", auth.RequirePermission("user.manage"), h.Roles)
	g.GET("/users", auth.RequirePermission("user.manage"), h.Users)
	g.POST("/users", auth.RequirePermission("user.manage"), h.CreateUser)
	g.PUT("/users/:id", auth.RequirePermission("user.manage"), h.UpdateUser)
	g.POST("/users/:id/reset-password", auth.RequirePermission("user.manage"), h.ResetPassword)
	g.GET("/store", h.Store)
	g.PUT("/store", auth.RequirePermission("store.manage"), h.UpdateStore)
	g.POST("/devices/:id/revoke", auth.RequirePermission("device.manage"), h.RevokeDevice)
	g.POST("/devices/:id/approve", auth.RequirePermission("device.manage"), h.ApproveDevice)
	g.POST("/devices/:id/restore", auth.RequirePermission("device.manage"), h.RestoreDevice)
	g.GET("/audit-logs", auth.RequirePermission("audit.read"), h.Audit)
}
