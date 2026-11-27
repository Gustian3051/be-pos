package sync

import (
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/audit"
	"github.com/pos/backend/internal/sales"
	"time"
)

func Register(r *gin.Engine, db *pgxpool.Pool, t *auth.TokenManager, s *sales.Repository, i *inventory.Repository, a *audit.Logger, offlineWindow time.Duration) {
	h := NewHandler(NewRepository(db, s, i, a, offlineWindow))
	g := r.Group("/api/v1/sync")
	g.Use(auth.RequireAuth(t), auth.HideCosts())
	g.POST("/push", h.Push)
	g.GET("/pull", h.Pull)
	g.GET("/devices", auth.RequirePermission("sync.monitor"), h.Devices)
}
