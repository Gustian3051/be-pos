package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"
)

func main() {
	_ = godotenv.Load()
	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" {
		log.Fatal("DATABASE_URL belum diisi")
	}

	ctx := context.Background()
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		log.Fatalf("koneksi database gagal: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	checks := []struct {
		name  string
		query string
	}{
		{
			name: "kolom cash_movements.fund_source",
			query: `SELECT EXISTS(
				SELECT 1 FROM information_schema.columns
				WHERE table_schema=current_schema() AND table_name='cash_movements'
				  AND column_name='fund_source' AND is_nullable='NO'
			)`,
		},
		{
			name: "kolom payments.fund_source",
			query: `SELECT EXISTS(
				SELECT 1 FROM information_schema.columns
				WHERE table_schema=current_schema() AND table_name='payments'
				  AND column_name='fund_source' AND is_nullable='NO'
			)`,
		},
		{
			name: "aturan jenis mutasi kas",
			query: `SELECT EXISTS(
				SELECT 1 FROM pg_constraint c
				JOIN pg_class t ON t.oid=c.conrelid
				JOIN pg_namespace n ON n.oid=t.relnamespace
				WHERE n.nspname=current_schema() AND t.relname='cash_movements'
				  AND c.conname='cash_movements_movement_type_check'
				  AND pg_get_constraintdef(c.oid) LIKE '%capital%'
				  AND pg_get_constraintdef(c.oid) LIKE '%expense%'
			)`,
		},
		{
			name: "skema utama diterapkan dengan checksum",
			query: `SELECT EXISTS(
				SELECT 1 FROM schema_migrations WHERE version='main' AND checksum<>''
			)`,
		},
	}

	for _, check := range checks {
		var ok bool
		if err := conn.QueryRow(ctx, check.query).Scan(&ok); err != nil {
			log.Fatalf("pemeriksaan %s gagal: %v", check.name, err)
		}
		if !ok {
			log.Fatalf("pemeriksaan %s tidak sesuai", check.name)
		}
		fmt.Printf("LULUS: %s\n", check.name)
	}
}
