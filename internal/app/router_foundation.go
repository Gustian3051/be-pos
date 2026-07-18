package app

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/pos/backend/internal/platform/httpx"
	platformmw "github.com/pos/backend/internal/platform/middleware"
)

func NewFoundationRouter(deps Dependencies) *gin.Engine {
	if deps.Config.Environment == "production" {
		gin.SetMode(gin.ReleaseMode)
	}
	r := gin.New()
	r.Use(platformmw.RequestID(), platformmw.SecurityHeaders(), platformmw.CORS(deps.Config.TrustedOrigins),
		platformmw.Gzip(), platformmw.BodyLimit(deps.Config.MaxBodyBytes), platformmw.Logger(deps.Log), platformmw.Recovery(deps.Log))
	r.GET("/health/live", func(c *gin.Context) { httpx.OK(c, gin.H{"status": "ok"}) })
	r.GET("/health/ready", func(c *gin.Context) {
		if err := deps.DB.Ping(c.Request.Context()); err != nil {
			httpx.Fail(c, http.StatusServiceUnavailable, "not_ready", "database tidak tersedia")
			return
		}
		httpx.OK(c, gin.H{"status": "ready"})
	})
	return r
}
