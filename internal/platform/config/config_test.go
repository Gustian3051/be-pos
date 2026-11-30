package config_test

import (
	"strings"
	"testing"

	"github.com/pos/backend/internal/platform/config"
)

func TestProductionRequiresTrustedProxies(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("APP_ENV", "production")
	t.Setenv("TRUSTED_PROXIES", " , ")
	if _, err := config.Load(); err == nil || !strings.Contains(err.Error(), "TRUSTED_PROXIES") {
		t.Fatalf("produksi tanpa proxy tepercaya: %v", err)
	}
	t.Setenv("TRUSTED_PROXIES", "172.16.0.0/12")
	if _, err := config.Load(); err != nil {
		t.Fatalf("produksi dengan proxy: %v", err)
	}
	t.Setenv("APP_ENV", "development")
	t.Setenv("TRUSTED_PROXIES", "")
	cfg, err := config.Load()
	if err != nil || cfg.LoginRateLimit != 10 || cfg.LoginAddressLimit != 300 {
		t.Fatalf("pengembangan: %+v %v", cfg, err)
	}
}
