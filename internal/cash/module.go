package cash

import (
	"github.com/pos/backend/internal/platform/idempotency"
	"log/slog"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/audit"
)

func Register(r *gin.Engine, db *pgxpool.Pool, a *audit.Logger, log *slog.Logger, t *auth.TokenManager) {
	h := NewHandler(NewRepository(db), a, log)
	g := r.Group("/api/v1")
	once := idempotency.Middleware(db)
	g.Use(auth.RequireAuth(t))
	g.GET("/shifts/current", auth.RequirePermission("shift.manage"), h.Current)
	g.POST("/shifts", auth.RequirePermission("shift.manage"), h.Open)
	g.POST("/shifts/:id/close", auth.RequirePermission("shift.manage"), h.Close)
	g.POST("/cash-movements", auth.RequirePermission("cash.manage"), once, h.Movement)
}
