// Command seed mengisi data contoh. Untuk mencoba aplikasi, bukan untuk toko
// sungguhan: semua akun memakai password yang sama.
//
//	SEED_PASSWORD=... DATABASE_URL=... go run ./cmd/seed
package main

import (
	"context"
	"log"
	"os"
	"strings"
	"time"

	"github.com/pos/backend/internal/platform/clock"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/seed"
)

func main() {
	url, password := os.Getenv("DATABASE_URL"), os.Getenv("SEED_PASSWORD")
	if url == "" || password == "" {
		log.Fatal("wajib: DATABASE_URL dan SEED_PASSWORD (10 sampai 128 karakter)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pool, err := db.Open(ctx, url)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	result, err := seed.Run(ctx, pool, clock.Real{}, password)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("akun baru: %s", strings.Join(result.Users, ", "))
	log.Printf("barang baru: %d", result.Products)
}
