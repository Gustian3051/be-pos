package sales_test

import (
	"testing"

	"github.com/pos/backend/internal/testkit"
)

func TestHistoryAccessAndCostRedaction(t *testing.T) {
	shop, coffee := stocked(t)
	sale := shop.Sell(mixedCart(coffee)...)
	id := sale.Str("data", "id")
	other := testkit.NewShop(shop.App)

	mine := shop.Cashier.Do("GET", "/api/v1/sales", nil)
	if mine.Status != 200 || mine.Len("data") != 1 || mine.Str("data", 0, "number") != "SL-000001" || contains(mine.Body, "cogs") {
		t.Fatalf("list: %d %s", mine.Status, mine.Body)
	}
	if r := other.Cashier.Do("GET", "/api/v1/sales", nil); r.Len("data") != 0 {
		t.Fatalf("kasir lain melihat: %s", r.Body)
	}
	for _, path := range []string{"/api/v1/sales/" + id, "/api/v1/sales/" + id + "/receipt"} {
		if r := other.Cashier.Do("GET", path, nil); r.Status != 404 {
			t.Fatalf("%s: %d", path, r.Status)
		}
		if r := shop.Cashier.Do("GET", path, nil); r.Status != 200 || contains(r.Body, "cogs") {
			t.Fatalf("%s: %d %s", path, r.Status, r.Body)
		}
		if r := shop.App.As("ADMIN").Do("GET", path, nil); r.Status != 403 {
			t.Fatalf("admin %s: %d", path, r.Status)
		}
	}
	full := shop.Owner.Do("GET", "/api/v1/sales/"+id, nil)
	if full.Status != 200 || full.Str("data", "cogs_rp") != "184500" || full.Len("data", "items") != 3 || full.Str("data", "items", 2, "cogs_rp") != "150000" {
		t.Fatalf("owner: %d %s", full.Status, full.Body)
	}
	if r := shop.Owner.Do("GET", "/api/v1/sales", nil); r.Len("data") != 1 || r.Str("data", 0, "cogs_rp") != "184500" {
		t.Fatalf("owner list: %s", r.Body)
	}
}

// AT-15 dan AT-16: cetak ulang tidak mengubah apa pun; struk memakai snapshot.
func TestReceiptIsImmutableSnapshot(t *testing.T) {
	shop, coffee := stocked(t)
	sale := shop.Sell(line(coffee.PU[2], "1"))
	path := "/api/v1/sales/" + sale.Str("data", "id") + "/receipt"
	before := shop.Cashier.Do("GET", path, nil)
	if before.Str("data", "number") != "SL-000001" || before.Str("data", "currency") != "IDR" || before.Str("data", "store_name_snapshot") != "Toko" ||
		before.Str("data", "total_rp") != "165000" || before.Str("data", "items", 0, "unit_price_rp") != "165000" ||
		before.Str("data", "payments", 0, "method") != "CASH" || before.Str("data", "cashier_name_snapshot") == "" {
		t.Fatalf("struk: %s", before.Body)
	}
	movements := count(t, shop.App, `SELECT count(*) FROM stock_movements`)
	shop.Owner.Do("PATCH", "/api/v1/products/"+coffee.ID, JSON{"name": "Nama Baru", "sku": coffee.Body["sku"]}, "If-Match", "1")
	shop.Owner.Do("PATCH", "/api/v1/products/"+coffee.ID+"/units/"+coffee.PU[2]+"/price", JSON{"selling_price_rp": "999999", "reason": "uji"}, "If-Match", "1")
	shop.Owner.Do("PATCH", "/api/v1/settings/store", JSON{"name": "Toko Baru"}, "If-Match", "1")
	for range 3 {
		if again := shop.Cashier.Do("GET", path, nil); again.Body != before.Body {
			t.Fatalf("berubah: %s", again.Body)
		}
	}
	if count(t, shop.App, `SELECT count(*) FROM stock_movements`) != movements || count(t, shop.App, `SELECT count(*) FROM cash_movements`) != 1 {
		t.Fatal("cetak ulang menulis data")
	}
}

func TestHistoryCursorHasNoDuplicates(t *testing.T) {
	shop, coffee := stocked(t)
	for range 3 { // jam uji diam, sehingga posted_at sama persis
		if r := shop.Sell(line(coffee.PU[2], "1")); r.Status != 201 {
			t.Fatal(r.Body)
		}
	}
	first := shop.Cashier.Do("GET", "/api/v1/sales?limit=2", nil)
	second := shop.Cashier.Do("GET", "/api/v1/sales?limit=2&cursor="+first.Str("meta", "next_cursor"), nil)
	seen := map[string]bool{first.Str("data", 0, "id"): true, first.Str("data", 1, "id"): true, second.Str("data", 0, "id"): true}
	if first.Len("data") != 2 || second.Len("data") != 1 || len(seen) != 3 || second.Get("meta", "next_cursor") != nil {
		t.Fatalf("%s | %s", first.Body, second.Body)
	}
}
