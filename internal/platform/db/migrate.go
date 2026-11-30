package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"slices"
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

var (
	errPreRelease = errors.New("database berasal dari versi sebelum rilis (skema 'main'); buat database baru")
	errChanged    = errors.New("migrasi yang sudah diterapkan berubah isinya; jangan ubah berkas yang sudah dirilis")
	errNewer      = errors.New("database lebih baru daripada aplikasi ini")
	errOutdated   = errors.New("database belum dimigrasi ke versi aplikasi ini")
)

type migration struct{ version, sql, checksum string }

// load membaca berkas NNNN_nama.sql, urut menurut versi.
func load(fsys fs.FS) ([]migration, error) {
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	out := make([]migration, 0, len(names))
	for _, name := range names {
		version, _, ok := strings.Cut(name, "_")
		if !ok || len(version) != 4 || strings.Trim(version, "0123456789") != "" {
			return nil, fmt.Errorf("nama migrasi harus NNNN_nama.sql: %s", name)
		}
		if len(out) > 0 && out[len(out)-1].version == version {
			return nil, fmt.Errorf("versi migrasi ganda: %s", version)
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version, string(data), Checksum(string(data))})
	}
	if len(out) == 0 {
		return nil, errors.New("tidak ada berkas migrasi")
	}
	return out, nil
}

// pending mencocokkan catatan database dengan berkas dan mengembalikan yang
// belum diterapkan.
func pending(ctx context.Context, q Querier, all []migration) ([]migration, error) {
	rows, err := q.Query(ctx, `SELECT version,checksum FROM schema_migrations`)
	if err != nil {
		return nil, fmt.Errorf("baca versi skema: %w", err)
	}
	applied := map[string]string{}
	var version, checksum string
	if _, err := pgx.ForEachRow(rows, []any{&version, &checksum}, func() error {
		applied[version] = checksum
		return nil
	}); err != nil {
		return nil, fmt.Errorf("baca versi skema: %w", err)
	}
	if _, old := applied["main"]; old {
		return nil, errPreRelease
	}
	var out []migration
	for _, m := range all {
		sum, done := applied[m.version]
		switch {
		case !done:
			out = append(out, m)
		case sum != m.checksum:
			return nil, fmt.Errorf("%w (%s)", errChanged, m.version)
		}
		delete(applied, m.version)
	}
	if len(applied) > 0 {
		return nil, errNewer
	}
	return out, nil
}

// Migrate menerapkan berkas yang belum diterapkan. Tiap berkas satu transaksi:
// berhasil seluruhnya atau tidak tercatat sama sekali.
func Migrate(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS) error {
	all, err := load(fsys)
	if err != nil {
		return err
	}
	for {
		done := false
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrationLock); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
				version text PRIMARY KEY, checksum text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
				return err
			}
			next, err := pending(ctx, tx, all)
			if err != nil || len(next) == 0 {
				done = true
				return err
			}
			if _, err := tx.Exec(ctx, next[0].sql); err != nil {
				return fmt.Errorf("migrasi %s: %w", next[0].version, err)
			}
			_, err = tx.Exec(ctx, `INSERT INTO schema_migrations(version,checksum) VALUES($1,$2)`, next[0].version, next[0].checksum)
			return err
		})
		if err != nil || done {
			return err
		}
	}
}

// CheckStartup menolak menjalankan API dengan role yang tidak disaring atau pada
// database yang versinya lain dari yang dikenal binary ini.
func CheckStartup(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS) error {
	if err := RequireRuntimeRole(ctx, pool); err != nil {
		return err
	}
	return CheckSchema(ctx, pool, fsys)
}

// CheckSchema memastikan database tepat setara dengan migrasi binary ini.
func CheckSchema(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS) error {
	all, err := load(fsys)
	if err != nil {
		return err
	}
	next, err := pending(ctx, pool, all)
	if err == nil && len(next) > 0 {
		err = errOutdated
	}
	return err
}
