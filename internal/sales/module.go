package sales

import (
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/audit"
)

func Register(r *gin.Engine, db *pgxpool.Pool, auditLog *audit.Logger, tokens *auth.TokenManager) *Repository {
	repo := NewRepository(db)
	h := NewHandler(repo, auditLog)
	g := r.Group("/api/v1/sales")
	g.Use(auth.RequireAuth(tokens), auth.HideCosts())
	g.GET("", auth.RequirePermission("sale.read"), h.List)
	g.GET("/:id", auth.RequirePermission("sale.read"), h.Get)
	g.GET("/:id/receipt", auth.RequirePermission("sale.read"), h.Receipt)
	g.POST("", auth.RequirePermission("sale.create"), h.Create)
	g.POST("/:id/returns", auth.RequirePermission("sale.return"), h.Return)
	g.POST("/:id/void", auth.RequirePermission("sale.return"), h.Void)
	return repo
}
