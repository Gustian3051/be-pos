// Package app merakit seluruh modul menjadi satu router.
package app

import (
	"net/http"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	_ "github.com/pos/backend/docs/swagger" // hasil swag init
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/cashier"
	"github.com/pos/backend/internal/catalog"
	"github.com/pos/backend/internal/importer"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/production"
	"github.com/pos/backend/internal/purchasing"
	"github.com/pos/backend/internal/reporting"
	"github.com/pos/backend/internal/sales"
	"github.com/pos/backend/internal/settings"
	"github.com/pos/backend/migrations"
)

func New(d httpx.Deps) *gin.Engine {
	if d.Cfg.Production() {
		gin.SetMode(gin.ReleaseMode)
	}
	r := gin.New()
	r.HandleMethodNotAllowed = true
	// Daftar proxy sudah divalidasi saat config dimuat; kosong = tidak ada.
	if err := r.SetTrustedProxies(d.Cfg.TrustedProxies); err != nil {
		panic(err)
	}
	r.Use(httpx.RequestID(), httpx.Logger(d.Log), httpx.Recovery(), httpx.SecurityHeaders(d.Cfg.Production()),
		httpx.CORS(d.Cfg.AppOrigin), httpx.BodyLimit(d.Cfg.MaxBodyBytes))
	r.NoRoute(func(c *gin.Context) { httpx.Fail(c, httpx.NotFound()) })
	r.NoMethod(func(c *gin.Context) {
		httpx.Fail(c, httpx.NewError(http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method tidak didukung."))
	})
	r.GET("/health/live", live)
	r.GET("/health/ready", ready(d))
	v1 := r.Group("/api/v1")
	auth.Register(v1, d)
	private := v1.Group("", auth.Authenticate(d))
	settings.Register(private, d)
	catalog.Register(private, d)
	importer.Register(private, d)
	inventory.Register(private, d)
	cashier.Register(private, d)
	purchasing.Register(private, d)
	production.Register(private, d)
	sales.Register(private, d)
	reporting.Register(private, d)
	// Peta API tidak dibuka di produksi.
	if !d.Cfg.Production() {
		r.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
	}
	return r
}

// @Summary  Proses hidup
// @Tags     health
// @Produce  json
// @Success  200 {object} map[string]any
// @Router   /health/live [get]
func live(c *gin.Context) { httpx.Data(c, http.StatusOK, gin.H{"status": "ok"}) }

// @Summary  Database dan skema siap
// @Tags     health
// @Produce  json
// @Success  200 {object} map[string]any
// @Failure  503 {object} httpx.ErrorEnvelope
// @Router   /health/ready [get]
func ready(d httpx.Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := db.CheckSchema(c.Request.Context(), d.Pool, migrations.Files); err != nil {
			httpx.Fail(c, httpx.NewError(http.StatusServiceUnavailable, "NOT_READY", "Layanan belum siap."))
			return
		}
		httpx.Data(c, http.StatusOK, gin.H{"status": "ready"})
	}
}
