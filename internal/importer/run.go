package importer

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/httpx"
)

// Import memeriksa lalu menulis baris di dalam transaksi pemanggil, semua atau
// tidak sama sekali. Rencana berisi kesalahan dikembalikan bersama galatnya.
func Import(ctx context.Context, tx pgx.Tx, d httpx.Deps, actor auth.Actor, rows []Row, source string) (Plan, error) {
	// Dua impor bersamaan dijalankan bergantian, yang kedua melihat hasil pertama.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM businesses WHERE id = app_business_id() FOR NO KEY UPDATE`); err != nil {
		return Plan{}, err
	}
	have, err := existing(ctx, tx)
	if err != nil {
		return Plan{}, err
	}
	plan := Build(rows, have)
	if len(plan.Errors) > 0 {
		return plan, httpx.Unprocessable("IMPORT_INVALID", "Berkas masih berisi kesalahan. Periksa lagi.")
	}
	if plan.StockRows > 0 && !actor.Has("inventory.opening") {
		return plan, httpx.Forbidden()
	}
	return plan, apply(ctx, tx, d, actor, plan, have, source)
}
