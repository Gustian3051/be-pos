package catalog

import (
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/audit"
)

func Register(r *gin.Engine, db *pgxpool.Pool, auditLog *audit.Logger, tokens *auth.TokenManager) {
	repo := NewRepository(db)
	handler := NewHandler(repo, NewService(repo), auditLog)
	g := r.Group("/api/v1")
	g.Use(auth.RequireAuth(tokens), auth.HideCosts())
	g.GET("/categories", handler.Categories)
	g.POST("/categories", auth.RequirePermission("product.manage"), handler.CreateCategory)
	g.PUT("/categories/:id", auth.RequirePermission("product.manage"), handler.UpdateCategory)
	g.DELETE("/categories/:id", auth.RequireRole("owner"), handler.DeleteCategory)
	g.GET("/units", handler.Units)
	g.POST("/units", auth.RequirePermission("product.manage"), handler.CreateUnit)
	g.PUT("/units/:id", auth.RequirePermission("product.manage"), handler.UpdateUnit)
	g.DELETE("/units/:id", auth.RequireRole("owner"), handler.DeleteUnit)
	g.GET("/products", handler.Products)
	g.GET("/products/:id", handler.Product)
	g.GET("/products/:id/recipe", handler.Recipe)
	g.POST("/products", auth.RequirePermission("product.manage"), handler.CreateProduct)
	g.PUT("/products/:id", auth.RequirePermission("product.manage"), handler.UpdateProduct)
	g.PUT("/products/:id/recipe", auth.RequirePermission("product.manage"), handler.SaveRecipe)
	g.DELETE("/products/:id", auth.RequireRole("owner"), handler.DeleteProduct)
	g.POST("/products/:id/units", auth.RequirePermission("product.manage"), handler.AddUnit)
	g.PUT("/product-units/:unit_id", auth.RequirePermission("product.manage"), handler.UpdateProductUnit)
	g.DELETE("/product-units/:unit_id", auth.RequireRole("owner"), handler.DeleteProductUnit)
	g.POST("/product-units/:unit_id/price-rules", auth.RequirePermission("product.manage"), handler.AddPriceRule)
	g.PUT("/price-rules/:id", auth.RequirePermission("product.manage"), handler.UpdatePriceRule)
	g.DELETE("/price-rules/:id", auth.RequirePermission("product.manage"), handler.DeletePriceRule)
	g.GET("/product-units/:unit_id/price-rules", handler.PriceRules)
}
