// Command api menjalankan HTTP API.
//
// @title                      POS API
// @version                    1.0
// @description                API POS toko. Autentikasi memakai cookie sesi; method yang mengubah data butuh header X-CSRF-Token.
// @BasePath                   /
// @securityDefinitions.apikey CSRFToken
// @in                         header
// @name                       X-CSRF-Token
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // zona waktu toko tersedia tanpa paket OS

	"github.com/pos/backend/internal/app"
	"github.com/pos/backend/internal/platform/clock"
	"github.com/pos/backend/internal/platform/config"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/migrations"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)
	if err := run(log); err != nil {
		log.Error("fatal", "error", err.Error())
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.CheckStartup(ctx, pool, migrations.Files); err != nil {
		return err
	}
	server := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           app.New(httpx.Deps{Pool: pool, Cfg: cfg, Clock: clock.Real{}, Log: log}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()
	log.Info("listening", "addr", cfg.HTTPAddr, "env", cfg.Env)
	select {
	case err := <-failed:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}
