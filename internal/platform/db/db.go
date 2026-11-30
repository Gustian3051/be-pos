// Package db berisi pool, transaksi dan migrasi PostgreSQL.
package db

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/platform/httpx"
)

// Querier dipenuhi oleh *pgxpool.Pool dan pgx.Tx.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Config menyiapkan konfigurasi pool dengan batas waktu lock dan statement.
func Config(url string) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("konfigurasi database: %w", err)
	}
	cfg.ConnConfig.RuntimeParams["lock_timeout"] = "5000"
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "30000"
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	cfg.PrepareConn = applyScope
	return cfg, nil
}

func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := Config(url)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("buat pool: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, nil
}

const maxAttempts = 3

var errBusy = httpx.NewError(http.StatusServiceUnavailable, "TEMPORARILY_UNAVAILABLE",
	"Server sedang sibuk. Ulangi dengan key yang sama.")

// InTx menjalankan fn dalam satu transaksi. Deadlock dan konflik serialisasi
// diulang terbatas, sehingga fn tidak boleh punya efek di luar transaksi.
func InTx(ctx context.Context, pool *pgxpool.Pool, opts pgx.TxOptions, fn func(pgx.Tx) error) error {
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err = pgx.BeginTxFunc(ctx, pool, opts, fn)
		switch Code(err) {
		case "40001", "40P01":
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt)*10*time.Millisecond + rand.N(20*time.Millisecond)):
			}
		case "55P03": // lock_timeout
			return errBusy
		default:
			return err
		}
	}
	return errBusy
}

// Code mengembalikan SQLSTATE, atau "" bila bukan error PostgreSQL.
func Code(err error) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code
	}
	return ""
}

// IsUnique melaporkan pelanggaran unique; tanpa constraints berarti yang mana pun.
func IsUnique(err error, constraints ...string) bool {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "23505" {
		return false
	}
	return len(constraints) == 0 || slices.Contains(constraints, pg.ConstraintName)
}
