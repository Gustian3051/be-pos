// Package config membaca konfigurasi dari environment.
package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Env                string
	HTTPAddr           string
	DatabaseURL        string
	AppOrigin          string
	TrustedProxies     []string
	MaxBodyBytes       int64
	SessionIdleTTL     time.Duration
	SessionAbsoluteTTL time.Duration
	LoginRateLimit     int // per alamat dan identitas
	LoginAddressLimit  int // per alamat, lintas identitas
	LoginRateWindow    time.Duration
}

func (c Config) Production() bool { return c.Env == "production" }

// Load menolak nilai yang salah alih-alih diam-diam memakai default.
func Load() (Config, error) {
	var errs []error
	str := func(key, fallback string) string {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
		return fallback
	}
	positive := func(key string, fallback int64) int64 {
		raw := str(key, "")
		if raw == "" {
			return fallback
		}
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v <= 0 {
			errs = append(errs, fmt.Errorf("%s harus angka positif", key))
		}
		return v
	}
	duration := func(key string, fallback time.Duration) time.Duration {
		raw := str(key, "")
		if raw == "" {
			return fallback
		}
		v, err := time.ParseDuration(raw)
		if err != nil || v <= 0 {
			errs = append(errs, fmt.Errorf("%s harus durasi positif", key))
		}
		return v
	}
	cfg := Config{
		Env:                str("APP_ENV", "development"),
		HTTPAddr:           str("HTTP_ADDR", "127.0.0.1:8090"),
		DatabaseURL:        str("DATABASE_URL", ""),
		AppOrigin:          strings.TrimRight(str("APP_ORIGIN", "http://localhost:3000"), "/"),
		MaxBodyBytes:       positive("MAX_BODY_BYTES", 1<<20),
		SessionIdleTTL:     duration("SESSION_IDLE_TTL", 30*time.Minute),
		SessionAbsoluteTTL: duration("SESSION_ABSOLUTE_TTL", 12*time.Hour),
		LoginRateLimit:     int(positive("LOGIN_RATE_LIMIT", 10)),
		LoginAddressLimit:  int(positive("LOGIN_ADDRESS_LIMIT", 300)),
		LoginRateWindow:    duration("LOGIN_RATE_WINDOW", time.Minute),
	}
	if cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL wajib diisi"))
	}
	for _, p := range strings.Split(str("TRUSTED_PROXIES", ""), ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, _, err := net.ParseCIDR(p); err != nil && net.ParseIP(p) == nil {
			errs = append(errs, fmt.Errorf("TRUSTED_PROXIES tidak valid: %s", p))
		}
		cfg.TrustedProxies = append(cfg.TrustedProxies, p)
	}
	// Tanpa ini semua pengguna terlihat dari alamat proxy dan berbagi batas masuk.
	if cfg.Production() && len(cfg.TrustedProxies) == 0 {
		errs = append(errs, errors.New("TRUSTED_PROXIES wajib diisi di produksi"))
	}
	return cfg, errors.Join(errs...)
}
