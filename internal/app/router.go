package app

import (
	"github.com/pos/backend/internal/media"
	"github.com/pos/backend/internal/platform/storage"
	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	_ "github.com/pos/backend/docs"
	"github.com/pos/backend/internal/admin"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/cash"
	"github.com/pos/backend/internal/catalog"
	"github.com/pos/backend/internal/customer"
	"github.com/pos/backend/internal/employee"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/purchase"
	"github.com/pos/backend/internal/report"
	"github.com/pos/backend/internal/sales"
	syncmodule "github.com/pos/backend/internal/sync"
)

func NewRouter(deps Dependencies) *gin.Engine {
	r := NewFoundationRouter(deps)
	// Peta API tidak dibuka di produksi.
	if deps.Config.Environment != "production" {
		r.GET("/swagger", func(c *gin.Context) { c.Redirect(302, "/swagger/index.html") })
		r.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
	}
	authModule := auth.Register(r, deps.Config, deps.DB, deps.Audit)
	catalog.Register(r, deps.DB, deps.Audit, authModule.Tokens)
	inventoryRepo := inventory.Register(r, deps.DB, deps.Audit, authModule.Tokens)
	salesRepo := sales.Register(r, deps.DB, deps.Audit, authModule.Tokens)
	customer.Register(r, deps.DB, deps.Audit, authModule.Tokens)
	employee.Register(r, deps.DB, deps.Audit, authModule.Tokens)
	purchase.Register(r, deps.DB, deps.Audit, authModule.Tokens)
	cash.Register(r, deps.DB, deps.Audit, deps.Log, authModule.Tokens)
	report.Register(r, deps.DB, authModule.Tokens)
	syncmodule.Register(r, deps.DB, authModule.Tokens, salesRepo, inventoryRepo, deps.Audit, deps.Config.OfflineGrantTTL)
	admin.Register(r, deps.DB, deps.Audit, authModule.Tokens)
	images, err := storage.New(storage.Config{
		Endpoint: deps.Config.StorageEndpoint, AccessKey: deps.Config.StorageAccessKey, SecretKey: deps.Config.StorageSecretKey,
		Bucket: deps.Config.StorageBucket, UseSSL: deps.Config.StorageUseSSL,
	})
	if err != nil {
		// Konfigurasi storage yang salah tidak boleh menghentikan transaksi.
		deps.Log.Error("storage_disabled", "error", err)
	}
	media.Register(r, deps.DB, images, deps.Audit, authModule.Tokens, deps.Config.MaxImageBytes)
	return r
}
