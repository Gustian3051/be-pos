package employee

import (
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/audit"
)

func Register(r *gin.Engine, db *pgxpool.Pool, auditLog *audit.Logger, tokens *auth.TokenManager) {
	handler := NewHandler(NewRepository(db), auditLog)
	g := r.Group("/api/v1/employees")
	g.Use(auth.RequireAuth(tokens), auth.RequireRole("owner"))
	g.GET("", handler.List)
	g.POST("", handler.Create)
	g.PUT("/:id", handler.Update)
	g.DELETE("/:id", handler.Delete)
	g.GET("/:id/salaries", handler.Salaries)
	g.POST("/:id/salaries", handler.CreateSalary)
	g.DELETE("/:id/salaries/:salary_id", handler.DeleteSalary)
}
