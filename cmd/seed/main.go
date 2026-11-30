// Command seed membuat dua usaha contoh berisi akun tiap role dan barang. Untuk
// mencoba aplikasi, bukan untuk pelanggan: semua akun berpassword sama.
// DATABASE_URL harus memakai role pemilik skema.
//
//	SEED_PASSWORD=... DATABASE_URL=... go run ./cmd/seed
package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/pos/backend/internal/platform/clock"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/seed"
)

func main() {
	url, password := os.Getenv("DATABASE_URL"), os.Getenv("SEED_PASSWORD")
	if url == "" || password == "" {
		log.Fatal("wajib: DATABASE_URL (pemilik skema) dan SEED_PASSWORD (10 sampai 128 karakter)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pool, err := db.Open(ctx, url)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	businesses, err := seed.Demo(ctx, pool, clock.Real{}, password)
	if err != nil {
		log.Fatal(err)
	}
	for _, b := range businesses {
		log.Printf("%s: kode %s, email %s, barang baru %d", b.Name, b.Code, b.Email, b.Products)
	}
}
