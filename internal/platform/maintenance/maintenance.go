// Package maintenance membersihkan data sementara yang tidak lagi dibutuhkan.
package maintenance

import (
	"context"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// IdempotencyRetention melebihi batas umur penjualan offline (31 hari),
	// sehingga kiriman ulang yang sah masih dikenali. Berlaku juga untuk baris
	// yang macet "diproses": sebelum itu tidak boleh dihapus.
	IdempotencyRetention = 35 * 24 * time.Hour
	// TombstoneRetention adalah umur riwayat penghapusan untuk perangkat
	// offline. Kursor sync yang lebih tua harus mulai dari awal.
	TombstoneRetention = 180 * 24 * time.Hour
	// Token kedaluwarsa tidak bisa dipakai lagi; sehari kelonggaran.
	expiredTokenGrace = 24 * time.Hour

	batchSize = 5000
)

// Result adalah jumlah baris yang dihapus.
type Result struct {
	IdempotencyKeys, RefreshTokens, Tombstones int64
}

// Sweep menjalankan satu putaran pembersihan. Aman dijalankan bersamaan oleh
// beberapa instance.
func Sweep(ctx context.Context, db *pgxpool.Pool) (Result, error) {
	var result Result
	now := time.Now()
	for _, task := range []struct {
		deleted *int64
		table   string
		column  string
		before  time.Time
	}{
		{&result.IdempotencyKeys, "idempotency_keys", "created_at", now.Add(-IdempotencyRetention)},
		{&result.RefreshTokens, "refresh_tokens", "expires_at", now.Add(-expiredTokenGrace)},
		{&result.Tombstones, "sync_tombstones", "deleted_at", now.Add(-TombstoneRetention)},
	} {
		// Dihapus bertahap agar tidak mengunci tabel kasir terlalu lama.
		query := "DELETE FROM " + task.table + " WHERE ctid IN (SELECT ctid FROM " + task.table + " WHERE " + task.column + "<$1 LIMIT $2)"
		for {
			tag, err := db.Exec(ctx, query, task.before, batchSize)
			if err != nil {
				return result, err
			}
			*task.deleted += tag.RowsAffected()
			if tag.RowsAffected() < batchSize {
				break
			}
		}
	}
	return result, nil
}

// Run membersihkan saat mulai lalu setiap interval, sampai ctx dibatalkan.
func Run(ctx context.Context, db *pgxpool.Pool, log *slog.Logger, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		sweepOnce(ctx, db, log)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// sweepOnce menahan panic: kegagalan pembersihan tidak boleh mematikan API.
func sweepOnce(ctx context.Context, db *pgxpool.Pool, log *slog.Logger) {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Error("maintenance_panic", "error", recovered, "stack", string(debug.Stack()))
		}
	}()
	result, err := Sweep(ctx, db)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		log.Error("maintenance_failed", "error", err)
		return
	}
	if result != (Result{}) {
		log.Info("maintenance_done", "idempotency_keys", result.IdempotencyKeys, "refresh_tokens", result.RefreshTokens, "sync_tombstones", result.Tombstones)
	}
}
