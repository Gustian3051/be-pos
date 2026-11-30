// Command migrate menerapkan migrasi yang belum diterapkan.
package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/migrations"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		log.Fatal("DATABASE_URL wajib diisi")
	}
	pool, err := db.Open(ctx, url)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool, migrations.Files); err != nil {
		log.Fatal(err)
	}
	log.Print("skema mutakhir")
}
