package db_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/testkit"
)

// single membuat pool satu koneksi, sehingga tiap pemakaian meneruskan koneksi
// bekas pemakaian sebelumnya.
func single(t *testing.T, owner *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	cfg, err := db.Config(owner.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

const settingsQuery = `SELECT current_setting('app.business_id', true) || '|' || current_setting('app.outlet_id', true)`

func TestScopeFollowsContextOnReusedConnection(t *testing.T) {
	pool := single(t, testkit.NewDB(t))
	a := db.Scope{Business: uuid.New(), Outlet: uuid.New()}
	b := db.Scope{Business: uuid.New(), Outlet: uuid.New()}
	none := context.Background()
	want := func(s db.Scope) string { return s.Business.String() + "|" + s.Outlet.String() }

	read := func(ctx context.Context) (got string) {
		t.Helper()
		if err := pool.QueryRow(ctx, settingsQuery).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	for i, step := range []struct {
		ctx  context.Context
		want string
	}{
		{db.WithScope(none, a), want(a)},
		{none, "|"},
		{db.WithScope(none, b), want(b)},
		{db.WithScope(none, a), want(a)},
		{none, "|"},
	} {
		if got := read(step.ctx); got != step.want {
			t.Fatalf("langkah %d: %q, mau %q", i, got, step.want)
		}
	}
	if err := db.InTx(db.WithScope(none, b), pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var got string
		if err := tx.QueryRow(none, settingsQuery).Scan(&got); err != nil {
			return err
		}
		if got != want(b) {
			t.Errorf("dalam transaksi: %q", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := read(none); got != "|" {
		t.Fatalf("setelah transaksi: %q", got)
	}
	if got, ok := db.ScopeFrom(db.WithScope(none, a)); !ok || got != a {
		t.Fatalf("ScopeFrom: %v %v", got, ok)
	}
	if _, ok := db.ScopeFrom(none); ok {
		t.Fatal("tanpa scope")
	}
}

func TestRequireRuntimeRole(t *testing.T) {
	owner := testkit.NewDB(t)
	if err := db.RequireRuntimeRole(context.Background(), owner); err == nil {
		t.Fatal("pemilik skema harus ditolak")
	}
	cfg, err := db.Config(owner.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE pos_app")
		return err
	}
	runtime, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if err := db.RequireRuntimeRole(context.Background(), runtime); err != nil {
		t.Fatalf("pos_app: %v", err)
	}
}
