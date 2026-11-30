// Package testkit menyiapkan database PostgreSQL asli per tes.
package testkit

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/migrations"
)

func databaseURL(t testing.TB, name string) string {
	t.Helper()
	u, err := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	if err != nil || u.Host == "" {
		t.Fatal("TEST_DATABASE_URL wajib diisi dengan role yang boleh CREATE DATABASE")
	}
	if name != "" {
		u.Path = "/" + name
	}
	return u.String()
}

// NewDB membuat database berisi skema, dihapus setelah tes selesai.
func NewDB(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool := NewEmptyDB(t)
	if err := db.Migrate(context.Background(), pool, migrations.Files); err != nil {
		t.Fatal(err)
	}
	return pool
}

// NewEmptyDB membuat database kosong, dihapus setelah tes selesai.
func NewEmptyDB(t testing.TB) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	name := fmt.Sprintf("pos_test_%x", uuid.New())
	admin, err := pgx.Connect(ctx, databaseURL(t, ""))
	if err != nil {
		t.Fatalf("koneksi database uji: %v", err)
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("buat database uji: %v", err)
	}
	t.Cleanup(func() {
		conn, err := pgx.Connect(ctx, databaseURL(t, ""))
		if err != nil {
			return
		}
		defer conn.Close(ctx)
		_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	pool, err := db.Open(ctx, databaseURL(t, name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// runtimePool memakai hak role pos_app, sama seperti produksi.
func runtimePool(t testing.TB, owner *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	cfg, err := db.Config(owner.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 20
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE pos_app")
		return err
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
