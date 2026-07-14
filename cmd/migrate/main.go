package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"
)

func main() {
	_ = godotenv.Load()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close(ctx)

	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		log.Fatal(err)
	}
	entries, err := filepath.Glob("migrations/*.sql")
	if err != nil {
		log.Fatal(err)
	}
	sort.Strings(entries)
	for _, path := range entries {
		version := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		var exists bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)`, version).Scan(&exists); err != nil {
			log.Fatal(err)
		}
		if exists {
			continue
		}
		body, err := os.ReadFile(path)
		if err != nil {
			log.Fatal(err)
		}
		if _, err := conn.Exec(ctx, string(body)); err != nil {
			log.Fatalf("migration %s: %v", version, err)
		}
		fmt.Printf("applied %s\n", version)
	}
}
