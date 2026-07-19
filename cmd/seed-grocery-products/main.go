package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	"github.com/pos/backend/internal/seed"
)

func main() {
	var storeID string
	var ownerUsername string
	var filePath string
	flag.StringVar(&storeID, "store-id", "", "ID toko tujuan")
	flag.StringVar(&ownerUsername, "username", "", "nama pengguna akun pemilik toko")
	flag.StringVar(&filePath, "file", "seeds/grocery_products_500.csv", "lokasi CSV produk sembako")
	flag.Parse()

	_ = godotenv.Load()
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		log.Fatal("DATABASE_URL wajib diisi pada .env")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	db, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if err = db.Ping(ctx); err != nil {
		log.Fatalf("database tidak dapat dihubungi: %v", err)
	}

	store, err := seed.ResolveStore(ctx, db, storeID, ownerUsername)
	if err != nil {
		log.Fatal(err)
	}
	file, err := os.Open(filePath)
	if err != nil {
		log.Fatalf("buka file seed: %v", err)
	}
	defer file.Close()
	products, err := seed.LoadGroceryProducts(file)
	if err != nil {
		log.Fatal(err)
	}
	if len(products) != 500 {
		log.Fatalf("file seed wajib berisi tepat 500 produk; ditemukan %d", len(products))
	}

	result, err := seed.SeedGroceryProducts(ctx, db, store, products)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("SELESAI: %d produk baru, %d produk diperbarui untuk %s (%s)\n", result.Created, result.Updated, store.Name, store.ID)
}
