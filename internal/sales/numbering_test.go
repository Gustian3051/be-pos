package sales_test

import (
	"context"
	"testing"
	"time"

	"github.com/pos/backend/internal/testkit"
)

// Penghitung nomor struk mengunci semua kasir usaha itu sampai commit, jadi
// baru boleh diambil setelah stok selesai ditulis.
func TestSaleNumberIsTakenAfterStockIsWritten(t *testing.T) {
	shop, coffee := stocked(t)
	if r := shop.Sell(mixedCart(coffee)...); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	ctx := context.Background()
	blocker, err := shop.App.Owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback(ctx)
	// Menahan penulisan stok tanpa menghalangi pembacaan.
	if _, err := blocker.Exec(ctx, `LOCK TABLE inventory_buckets IN SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	quote := shop.Quote(line(coffee.PU[0], "1"))
	body := shop.CheckoutBody(quote)
	done := make(chan testkit.Response, 1)
	go func() {
		done <- shop.Cashier.Do("POST", "/api/v1/sales", body, "Idempotency-Key", "nomor-struk-uji-1")
	}()
	waitUntilBlocked(t, shop.App)
	var value int
	if err := shop.App.Owner.QueryRow(ctx, `SELECT value FROM number_counters WHERE business_id=$1 AND kind='sale' FOR UPDATE NOWAIT`,
		shop.App.Scope.Business).Scan(&value); err != nil {
		t.Errorf("penghitung sudah terkunci saat stok belum ditulis: %v", err)
	}
	if err := blocker.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if r := <-done; r.Status != 201 || r.Str("data", "number") != "SL-000002" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func waitUntilBlocked(t *testing.T, a *testkit.App) {
	t.Helper()
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		if count(t, a, `SELECT count(*)::int FROM pg_locks WHERE NOT granted AND relation='inventory_buckets'::regclass
			AND database=(SELECT oid FROM pg_database WHERE datname=current_database())`) > 0 {
			return
		}
		<-time.After(20 * time.Millisecond)
	}
	t.Fatal("checkout tidak tertahan pada penulisan stok")
}
