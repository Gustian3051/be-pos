package customer

import (
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/audit"
	"github.com/pos/backend/internal/platform/idempotency"
)

func Register(r *gin.Engine, db *pgxpool.Pool, a *audit.Logger, t *auth.TokenManager) {
	h := NewHandler(NewRepository(db), a)
	g := r.Group("/api/v1")
	once := idempotency.Middleware(db)
	g.Use(auth.RequireAuth(t))
	g.GET("/customers", auth.RequirePermission("customer.read"), h.List)
	g.POST("/customers", auth.RequirePermission("customer.manage"), h.Create)
	g.PUT("/customers/:id", auth.RequirePermission("customer.manage"), h.Update)
	g.DELETE("/customers/:id", auth.RequireRole("owner"), h.Delete)
	g.GET("/receivables", auth.RequirePermission("debt.read"), h.Receivables)
	g.POST("/receivables/:id/payments", auth.RequirePermission("debt.pay"), once, h.Pay)
	g.GET("/receivables/:id/reminder", auth.RequirePermission("debt.read"), h.Reminder)
}
