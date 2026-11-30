package db_test

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/testkit"
	"github.com/pos/backend/migrations"
)

func files(pairs ...string) fstest.MapFS {
	out := fstest.MapFS{}
	for i := 0; i+1 < len(pairs); i += 2 {
		out[pairs[i]] = &fstest.MapFile{Data: []byte(pairs[i+1])}
	}
	return out
}

const (
	first  = "CREATE TABLE a(id int); INSERT INTO a VALUES (1),(2);"
	second = "ALTER TABLE a ADD COLUMN b int; UPDATE a SET b = id * 10;"
)

func TestMigrateAppliesInOrderAndOnlyNew(t *testing.T) {
	ctx := context.Background()
	pool := testkit.NewEmptyDB(t)
	one := files("0001_a.sql", first)
	for range 2 {
		if err := db.Migrate(ctx, pool, one); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.CheckSchema(ctx, pool, one); err != nil {
		t.Fatal(err)
	}
	two := files("0002_b.sql", second, "0001_a.sql", first)
	if err := db.CheckSchema(ctx, pool, two); err == nil {
		t.Fatal("database lama harus ditolak sebelum dimigrasi")
	}
	if err := db.Migrate(ctx, pool, two); err != nil {
		t.Fatal(err)
	}
	var sum int
	if err := pool.QueryRow(ctx, `SELECT sum(b) FROM a`).Scan(&sum); err != nil || sum != 30 {
		t.Fatalf("data lama: %d %v", sum, err)
	}
	if err := db.CheckSchema(ctx, pool, two); err != nil {
		t.Fatal(err)
	}
	// Binary lama atas database yang lebih baru.
	if err := db.CheckSchema(ctx, pool, one); err == nil {
		t.Fatal("database lebih baru harus ditolak")
	}
	if err := db.Migrate(ctx, pool, one); err == nil {
		t.Fatal("migrasi binary lama atas database baru harus ditolak")
	}
}

func TestMigrateRejectsChangesAndPartialFailure(t *testing.T) {
	ctx := context.Background()
	pool := testkit.NewEmptyDB(t)
	if err := db.Migrate(ctx, pool, files("0001_a.sql", first)); err != nil {
		t.Fatal(err)
	}
	changed := files("0001_a.sql", first+"\n-- berubah\n")
	if err := db.Migrate(ctx, pool, changed); err == nil {
		t.Fatal("isi berubah harus ditolak")
	}
	if err := db.CheckSchema(ctx, pool, changed); err == nil {
		t.Fatal("CheckSchema harus menolak isi berubah")
	}
	broken := files("0001_a.sql", first, "0002_b.sql", "ALTER TABLE a ADD COLUMN c int; SELECT gagal;")
	if err := db.Migrate(ctx, pool, broken); err == nil {
		t.Fatal("migrasi rusak harus gagal")
	}
	var versions, columns int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM schema_migrations),
		(SELECT count(*) FROM information_schema.columns WHERE table_name='a')`).Scan(&versions, &columns); err != nil || versions != 1 || columns != 1 {
		t.Fatalf("setengah jadi: %d %d %v", versions, columns, err)
	}
}

func TestMigrateRejectsPreReleaseDatabase(t *testing.T) {
	ctx := context.Background()
	pool := testkit.NewEmptyDB(t)
	if _, err := pool.Exec(ctx, `CREATE TABLE schema_migrations(version text PRIMARY KEY, checksum text NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now()); INSERT INTO schema_migrations(version,checksum) VALUES('main','x')`); err != nil {
		t.Fatal(err)
	}
	err := db.Migrate(ctx, pool, files("0001_a.sql", first))
	if err == nil || !strings.Contains(err.Error(), "buat database baru") {
		t.Fatalf("database lama: %v", err)
	}
}

func TestEmbeddedMigrationsApply(t *testing.T) {
	ctx := context.Background()
	pool := testkit.NewDB(t) // sudah dimigrasi sekali
	if err := db.Migrate(ctx, pool, migrations.Files); err != nil {
		t.Fatalf("re-run: %v", err)
	}
	if err := db.CheckSchema(ctx, pool, migrations.Files); err != nil {
		t.Fatalf("check: %v", err)
	}
}

func TestChecksumIgnoresLineEndings(t *testing.T) {
	if db.Checksum("a\r\nb\r\n") != db.Checksum("a\nb\n") {
		t.Fatal("CRLF mengubah checksum")
	}
}
