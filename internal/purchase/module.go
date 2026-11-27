package purchase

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
	g.GET("/suppliers", auth.RequirePermission("supplier.manage"), h.Suppliers)
	g.POST("/suppliers", auth.RequirePermission("supplier.manage"), h.CreateSupplier)
	g.PUT("/suppliers/:id", auth.RequirePermission("supplier.manage"), h.UpdateSupplier)
	g.DELETE("/suppliers/:id", auth.RequireRole("owner"), h.DeleteSupplier)
	g.GET("/purchases", auth.RequirePermission("purchase.manage"), h.List)
	g.POST("/purchases", auth.RequirePermission("purchase.manage"), once, h.Create)
	g.GET("/purchases/suggestions", auth.RequirePermission("purchase.manage"), h.Suggestions)
	g.GET("/purchases/:id", auth.RequirePermission("purchase.manage"), h.Get)
	g.POST("/purchases/:id/receive", auth.RequirePermission("purchase.manage"), once, h.Receive)
	g.POST("/purchases/:id/returns", auth.RequirePermission("purchase.manage"), once, h.Return)
	g.POST("/purchases/:id/cancel", auth.RequirePermission("purchase.manage"), h.Cancel)
	g.POST("/purchases/:id/close", auth.RequirePermission("purchase.manage"), h.Close)
	g.GET("/payables", auth.RequirePermission("purchase.manage"), h.Payables)
	g.POST("/payables", auth.RequirePermission("purchase.manage"), once, h.CreateManualPayable)
	g.GET("/payables/:id/payments", auth.RequirePermission("purchase.manage"), h.PayablePayments)
	g.POST("/payables/:id/payments", auth.RequirePermission("purchase.manage"), once, h.Pay)
	g.GET("/supplier-receivables", auth.RequirePermission("purchase.manage"), h.SupplierReceivables)
	g.POST("/supplier-receivables", auth.RequirePermission("purchase.manage"), once, h.CreateSupplierReceivable)
	g.GET("/supplier-receivables/:id/payments", auth.RequirePermission("purchase.manage"), h.SupplierReceivablePayments)
	g.POST("/supplier-receivables/:id/payments", auth.RequirePermission("purchase.manage"), once, h.PaySupplierReceivable)
	g.GET("/supplier-debts/summary", auth.RequirePermission("purchase.manage"), h.DebtSummary)
}
