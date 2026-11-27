package auth

import (
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/config"
	"github.com/pos/backend/internal/platform/audit"
	platformmw "github.com/pos/backend/internal/platform/middleware"
)

type Module struct {
	Tokens  *TokenManager
	Service *Service
	Handler *Handler
}

func Register(r *gin.Engine, cfg config.Config, db *pgxpool.Pool, auditLog *audit.Logger) *Module {
	tokens := NewTokenManager(cfg.JWTSecret, cfg.AccessTokenTTL, cfg.OfflineGrantTTL).WithDatabase(db)
	repo := NewRepository(db)
	service := NewService(repo, tokens, cfg.RefreshTokenTTL)
	handler := NewHandler(service, repo, auditLog)
	limiter := platformmw.NewRateLimiter(cfg.LoginRateLimit, cfg.LoginRateWindow)
	public := r.Group("/api/v1/auth")
	// Pendaftaran dan penyegaran token dibatasi terpisah dari login. Penyegaran
	// lebih longgar karena banyak kasir bisa berbagi satu IP.
	registerLimit := platformmw.NewRateLimiter(cfg.LoginRateLimit, cfg.LoginRateWindow).Middleware()
	refreshLimit := platformmw.NewRateLimiter(cfg.LoginRateLimit*6, cfg.LoginRateWindow).Middleware()
	public.POST("/register", registerLimit, handler.Register)
	public.POST("/bootstrap", registerLimit, handler.Register)
	public.POST("/login", limiter.Middleware(), handler.Login)
	public.POST("/refresh", refreshLimit, handler.Refresh)
	public.POST("/logout", handler.Logout)
	protected := r.Group("/api/v1")
	protected.Use(RequireAuth(tokens))
	protected.GET("/me", handler.Me)
	protected.POST("/auth/offline-grant", handler.OfflineGrant)
	return &Module{Tokens: tokens, Service: service, Handler: handler}
}
