package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/joho/godotenv"

	"github.com/pos/backend/internal/app"
	"github.com/pos/backend/internal/config"
	"github.com/pos/backend/internal/platform/audit"
	"github.com/pos/backend/internal/platform/database"
	_ "github.com/pos/backend/internal/swaggerdocs"
)

// @title WarungKasir Backend API
// @version 2.0.0
// @description API POS offline-first untuk sembako, kafe/restoran, apotek, dan toko bangunan. Mendukung karyawan, gaji, serta HPP rata-rata tertimbang dan resep.
// @BasePath /api/v1
// @schemes http https
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Masukkan token dengan format: Bearer {token}
func main() {
	_ = godotenv.Load()
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load()
	if err != nil {
		log.Error("invalid_configuration", "error", err)
		os.Exit(1)
	}
	ctx := context.Background()
	db, err := database.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Error("database_unavailable", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	deps := app.Dependencies{Config: cfg, DB: db, Log: log, Audit: audit.New(db, log)}
	router := app.NewRouter(deps)
	server := &http.Server{Addr: cfg.HTTPAddr, Handler: router, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}

	go func() {
		log.Info("server_started", "addr", cfg.HTTPAddr)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("server_failed", "error", err)
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Error("shutdown_failed", "error", err)
	}
}
