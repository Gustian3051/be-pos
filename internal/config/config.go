package config

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Environment     string
	HTTPAddr        string
	DatabaseURL     string
	JWTSecret       string
	AccessTokenTTL  time.Duration
	RefreshTokenTTL time.Duration
	OfflineGrantTTL time.Duration
	TrustedOrigins  []string
	MaxBodyBytes    int64
	LoginRateLimit  int
	LoginRateWindow time.Duration
	StoreTimezone   string
}

func Load() (Config, error) {
	cfg := Config{
		Environment:     get("APP_ENV", "development"),
		HTTPAddr:        get("HTTP_ADDR", ":8080"),
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		JWTSecret:       os.Getenv("JWT_SECRET"),
		AccessTokenTTL:  duration("ACCESS_TOKEN_TTL", 15*time.Minute),
		RefreshTokenTTL: duration("REFRESH_TOKEN_TTL", 7*24*time.Hour),
		OfflineGrantTTL: duration("OFFLINE_GRANT_TTL", 72*time.Hour),
		TrustedOrigins:  split(get("TRUSTED_ORIGINS", "http://localhost:3000")),
		MaxBodyBytes:    int64Value("MAX_BODY_BYTES", 2<<20),
		LoginRateLimit:  intValue("LOGIN_RATE_LIMIT", 10),
		LoginRateWindow: duration("LOGIN_RATE_WINDOW", time.Minute),
		StoreTimezone:   get("STORE_TIMEZONE", "Asia/Jakarta"),
	}
	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	if len(cfg.JWTSecret) < 32 {
		return Config{}, errors.New("JWT_SECRET must contain at least 32 characters")
	}
	if _, err := time.LoadLocation(cfg.StoreTimezone); err != nil {
		return Config{}, errors.New("STORE_TIMEZONE is invalid")
	}
	return cfg, nil
}

func get(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func duration(key string, fallback time.Duration) time.Duration {
	value, err := time.ParseDuration(get(key, fallback.String()))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func intValue(key string, fallback int) int {
	value, err := strconv.Atoi(get(key, strconv.Itoa(fallback)))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func int64Value(key string, fallback int64) int64 {
	value, err := strconv.ParseInt(get(key, strconv.FormatInt(fallback, 10)), 10, 64)
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func split(value string) []string {
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			result = append(result, part)
		}
	}
	return result
}
