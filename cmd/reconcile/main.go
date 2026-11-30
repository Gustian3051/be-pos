// Command reconcile memeriksa stok, kas dan dokumen tiap usaha tanpa mengubah
// apa pun. DATABASE_URL harus memakai role pemilik skema. Kode keluar 0 bersih,
// 1 ada selisih, 2 gagal memeriksa.
package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/pos/backend/internal/operator"
	"github.com/pos/backend/internal/platform/db"
)

func main() { os.Exit(run()) }

func run() int {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	pool, err := db.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Print(err)
		return 2
	}
	defer pool.Close()
	results, err := operator.Reconcile(ctx, pool)
	if err != nil {
		log.Print(err)
		return 2
	}
	status := 0
	for _, r := range results {
		for _, m := range r.Mismatches {
			status = 1
			log.Printf("SELISIH usaha %s: %s %s: %s", r.Code, m.Check, m.EntityID, m.Detail)
		}
	}
	if status == 0 {
		log.Printf("rekonsiliasi bersih (%d usaha)", len(results))
	}
	return status
}
