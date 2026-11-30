package httpx

import (
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/platform/clock"
	"github.com/pos/backend/internal/platform/config"
)

// Deps adalah kebutuhan bersama tiap modul. Diletakkan di sini agar tidak
// terjadi impor melingkar.
type Deps struct {
	Pool  *pgxpool.Pool
	Cfg   config.Config
	Clock clock.Clock
	Log   *slog.Logger
}
