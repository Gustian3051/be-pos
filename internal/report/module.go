package report

import (
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pos/backend/internal/auth"
)

func Register(r *gin.Engine, db *pgxpool.Pool, t *auth.TokenManager) {
	h := NewHandler(NewRepository(db))
	g := r.Group("/api/v1/reports")
	g.Use(auth.RequireAuth(t))
	g.GET("/sales-summary", auth.RequirePermission("report.operational"), h.Summary)
	g.GET("/products", auth.RequirePermission("report.operational"), h.Products)
	g.GET("/inventory-overview", auth.RequirePermission("report.operational"), h.InventoryOverview)
	g.GET("/inventory", auth.RequirePermission("report.operational"), h.Inventory)
	g.GET("/inventory-movements", auth.RequirePermission("report.operational"), h.InventoryMovements)
	g.GET("/prices", auth.RequirePermission("report.operational"), h.Prices)
	g.GET("/receivables", auth.RequirePermission("report.financial"), h.Receivables)
	g.GET("/payables", auth.RequirePermission("report.financial"), h.Payables)
	g.GET("/export/:type", auth.RequirePermission("report.operational"), h.Export)
}
