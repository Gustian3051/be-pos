package db_test

import (
	"context"
	"testing"

	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/testkit"
	"github.com/pos/backend/migrations"
)

// API menolak jalan bila versi database tidak sama dengan yang dikenalnya.
func TestStartupRefusesWrongSchemaOrRole(t *testing.T) {
	a := testkit.NewApp(t)
	ctx := context.Background()
	if err := db.CheckStartup(ctx, a.Pool, migrations.Files); err != nil {
		t.Fatalf("skema mutakhir: %v", err)
	}
	if err := db.CheckStartup(ctx, a.Owner, migrations.Files); err == nil {
		t.Error("pemilik skema diterima")
	}
	if _, err := a.Owner.Exec(ctx, `INSERT INTO schema_migrations(version,checksum) VALUES('9999','x')`); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckStartup(ctx, a.Pool, migrations.Files); err == nil {
		t.Error("database lebih baru diterima")
	}
	if _, err := a.Owner.Exec(ctx, `DELETE FROM schema_migrations`); err != nil {
		t.Fatal(err)
	}
	if err := db.CheckStartup(ctx, a.Pool, migrations.Files); err == nil {
		t.Error("database tertinggal diterima")
	}
}
