package db_test

import (
	"context"
	"testing"

	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/testkit"
	"github.com/pos/backend/migrations"
)

func TestMigrateIsIdempotentAndDetectsDrift(t *testing.T) {
	ctx := context.Background()
	pool := testkit.NewDB(t) // sudah dimigrasi sekali
	if err := db.Migrate(ctx, pool, migrations.SQL); err != nil {
		t.Fatalf("re-run: %v", err)
	}
	if err := db.CheckSchema(ctx, pool, migrations.SQL); err != nil {
		t.Fatalf("check: %v", err)
	}
	changed := migrations.SQL + "\n-- berubah\n"
	if err := db.Migrate(ctx, pool, changed); err == nil {
		t.Fatal("checksum berbeda harus ditolak")
	}
	if err := db.CheckSchema(ctx, pool, changed); err == nil {
		t.Fatal("CheckSchema harus menolak checksum berbeda")
	}
}

func TestChecksumIgnoresLineEndings(t *testing.T) {
	if db.Checksum("a\r\nb\r\n") != db.Checksum("a\nb\n") {
		t.Fatal("CRLF mengubah checksum")
	}
}
