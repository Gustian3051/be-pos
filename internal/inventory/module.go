package inventory

import (
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/audit"
)

func Register(r *gin.Engine, db *pgxpool.Pool, auditLog *audit.Logger, tokens *auth.TokenManager) *Repository {
	repo := NewRepository(db)
	h := NewHandler(repo, auditLog)
	g := r.Group("/api/v1/inventory")
	g.Use(auth.RequireAuth(tokens))
	g.GET("/balances", h.Balances)
	g.GET("/products/:product_id/card", auth.RequireAnyPermission("inventory.manage", "report.operational", "report.financial"), h.Card)
	g.POST("/adjustments", auth.RequirePermission("inventory.manage"), h.Adjust)
	g.POST("/opnames", auth.RequirePermission("inventory.manage"), h.CreateOpname)
	g.PUT("/opnames/:id/items", auth.RequirePermission("inventory.manage"), h.SetOpnameItems)
	g.POST("/opnames/:id/confirm", auth.RequirePermission("inventory.manage"), h.ConfirmOpname)
	return repo
}
