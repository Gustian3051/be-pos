package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const migrationLock = 0x706f73 // "pos"

// Checksum tidak bergantung pada akhir baris agar sama di Windows dan Linux.
func Checksum(sql string) string {
	sum := sha256.Sum256([]byte(strings.ReplaceAll(sql, "\r\n", "\n")))
	return hex.EncodeToString(sum[:])
}

var errDrift = errors.New("skema berbeda dengan migrations/main.sql; buat ulang database")

// Migrate menerapkan seluruh skema satu kali. Menjalankannya lagi tanpa
// perubahan tidak melakukan apa-apa.
func Migrate(ctx context.Context, pool *pgxpool.Pool, sql string) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrationLock); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
			version text PRIMARY KEY, checksum text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
			return err
		}
		var applied string
		err := tx.QueryRow(ctx, `SELECT checksum FROM schema_migrations WHERE version='main'`).Scan(&applied)
		switch {
		case err == nil && applied == Checksum(sql):
			return nil
		case err == nil:
			return errDrift
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		if _, err := tx.Exec(ctx, sql); err != nil {
			return fmt.Errorf("terapkan skema: %w", err)
		}
		_, err = tx.Exec(ctx, `INSERT INTO schema_migrations(version,checksum) VALUES('main',$1)`, Checksum(sql))
		return err
	})
}

// CheckSchema memastikan database cocok dengan skema binary ini.
func CheckSchema(ctx context.Context, pool *pgxpool.Pool, sql string) error {
	var applied string
	if err := pool.QueryRow(ctx, `SELECT checksum FROM schema_migrations WHERE version='main'`).Scan(&applied); err != nil {
		return fmt.Errorf("baca versi skema: %w", err)
	}
	if applied != Checksum(sql) {
		return errDrift
	}
	return nil
}
