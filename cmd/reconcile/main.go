// Command reconcile memeriksa konsistensi data tanpa mengubahnya. Kode keluar
// 1 bila ada selisih, 2 bila pemeriksaan gagal.
package main

import (
	"context"
	"log"
	"os"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/cashier"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/purchasing"
	"github.com/pos/backend/internal/sales"
)

func main() { os.Exit(run()) }

func run() int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	pool, err := db.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Print(err)
		return 2
	}
	defer pool.Close()
	var mismatches []inventory.Mismatch
	// Satu snapshot agar transaksi yang sedang berjalan tidak tampak sebagai selisih.
	err = db.InTx(ctx, pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		checks := slices.Concat(purchasing.Checks, cashier.Checks, sales.Checks)
		mismatches, err = inventory.Reconcile(ctx, tx, checks...)
		return err
	})
	if err != nil {
		log.Print(err)
		return 2
	}
	for _, m := range mismatches {
		log.Printf("SELISIH %s %s: %s", m.Check, m.EntityID, m.Detail)
	}
	if len(mismatches) > 0 {
		return 1
	}
	log.Print("rekonsiliasi bersih")
	return 0
}
