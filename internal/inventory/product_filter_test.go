package inventory_test

import (
	"strings"
	"testing"

	"github.com/pos/backend/internal/testkit"
)

// Layar kasir mengambil stok semua kartu dengan satu permintaan.
func TestListByProductIDs(t *testing.T) {
	a := testkit.NewApp(t)
	owner, cashier := a.As("OWNER"), a.As("CASHIER")
	first, second, _ := owner.Coffee(), owner.Coffee(), owner.Coffee()
	r := cashier.Do("GET", "/api/v1/inventory?product_id="+first.ID+"&product_id="+second.ID, nil)
	if r.Status != 200 || r.Len("data") != 2 || strings.Contains(r.Body, "value_rp") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if x := cashier.Do("GET", "/api/v1/inventory?product_id=x", nil); x.Status != 422 {
		t.Fatalf("bukan UUID: %d %s", x.Status, x.Body)
	}
	many := strings.Repeat("product_id="+first.ID+"&", 101)
	if x := cashier.Do("GET", "/api/v1/inventory?"+many, nil); x.Status != 422 {
		t.Fatalf("terlalu banyak: %d", x.Status)
	}
}
