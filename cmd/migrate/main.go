package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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
	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" {
		log.Fatal("DATABASE_URL belum diisi")
	}
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close(ctx)

	// Hanya satu proses migrasi pada satu waktu; kunci lepas saat koneksi ditutup.
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtext('warungkasir:migrate'))`); err != nil {
		log.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		log.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `ALTER TABLE schema_migrations ADD COLUMN IF NOT EXISTS checksum text NOT NULL DEFAULT ''`); err != nil {
		log.Fatal(err)
	}

	// Database dari susunan migrasi lama tidak dapat ditimpa main.sql.
	var outdated bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version='001_initial_schema')
		AND NOT EXISTS(SELECT 1 FROM schema_migrations WHERE version='main')`).Scan(&outdated); err != nil {
		log.Fatal(err)
	}
	if outdated {
		log.Fatal("database masih memakai migrasi lama; buat ulang database (docker compose down -v) lalu jalankan migrasi lagi")
	}

	entries, err := filepath.Glob("migrations/*.sql")
	if err != nil {
		log.Fatal(err)
	}
	if len(entries) == 0 {
		log.Fatal("folder migrations tidak ditemukan; jalankan dari akar proyek")
	}
	sort.Strings(entries)
	for _, path := range entries {
		version := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		body, err := os.ReadFile(path)
		if err != nil {
			log.Fatal(err)
		}
		// Akhiran baris tidak ikut dihitung agar sama di Windows dan Linux.
		sum := sha256.Sum256([]byte(strings.ReplaceAll(string(body), "\r\n", "\n")))
		checksum := hex.EncodeToString(sum[:])
		var applied string
		err = conn.QueryRow(ctx, `SELECT checksum FROM schema_migrations WHERE version=$1`, version).Scan(&applied)
		if err == nil {
			// File yang sudah diterapkan lalu diubah tidak akan dijalankan lagi.
			if applied != checksum {
				log.Fatalf("migrations/%s.sql berubah sejak diterapkan; buat ulang database (docker compose down -v) lalu jalankan migrasi lagi", version)
			}
			continue
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			log.Fatal(err)
		}
		if _, err := conn.Exec(ctx, string(body)); err != nil {
			log.Fatalf("migration %s: %v", version, err)
		}
		if _, err := conn.Exec(ctx, `INSERT INTO schema_migrations(version,checksum) VALUES($1,$2) ON CONFLICT (version) DO UPDATE SET checksum=EXCLUDED.checksum`, version, checksum); err != nil {
			log.Fatalf("record migration %s: %v", version, err)
		}
		fmt.Printf("applied %s\n", version)
	}
}
