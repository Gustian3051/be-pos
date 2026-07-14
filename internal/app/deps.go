package app

import (
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/config"
	"github.com/pos/backend/internal/platform/audit"
)

type Dependencies struct {
	Config config.Config
	DB     *pgxpool.Pool
	Log    *slog.Logger
	Audit  *audit.Logger
}
