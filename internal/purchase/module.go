package purchase

import (
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/audit"
)

func Register(r *gin.Engine, db *pgxpool.Pool, a *audit.Logger, t *auth.TokenManager) {
	h := NewHandler(NewRepository(db), a)
	g := r.Group("/api/v1")
	g.Use(auth.RequireAuth(t))
	g.GET("/suppliers", auth.RequirePermission("supplier.manage"), h.Suppliers)
	g.POST("/suppliers", auth.RequirePermission("supplier.manage"), h.CreateSupplier)
	g.PUT("/suppliers/:id", auth.RequirePermission("supplier.manage"), h.UpdateSupplier)
	g.GET("/purchases", auth.RequirePermission("purchase.manage"), h.List)
	g.POST("/purchases", auth.RequirePermission("purchase.manage"), h.Create)
	g.GET("/purchases/suggestions", auth.RequirePermission("purchase.manage"), h.Suggestions)
	g.POST("/purchases/:id/receive", auth.RequirePermission("purchase.manage"), h.Receive)
	g.POST("/purchases/:id/returns", auth.RequirePermission("purchase.manage"), h.Return)
	g.POST("/payables/:id/payments", auth.RequirePermission("purchase.manage"), h.Pay)
}
