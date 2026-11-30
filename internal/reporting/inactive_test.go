package reporting_test

import (
	"strings"
	"testing"

	"github.com/pos/backend/internal/testkit"
)

// Barang yang dinonaktifkan tetapi masih ada di rak tetap bernilai (BR-12).
func TestStockReportKeepsInactiveProductsWithStock(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	stocked, empty := owner.Coffee(), owner.Coffee()
	owner.Opening(stocked.ID, stocked.PU[0], "40", "600000")
	for _, p := range []testkit.Product{stocked, empty} {
		if r := owner.Do("PATCH", "/api/v1/products/"+p.ID, JSON{"is_active": false}, "If-Match", "1"); r.Status != 200 {
			t.Fatal(r.Body)
		}
	}
	r := owner.Do("GET", "/api/v1/reports/stock", nil)
	if r.Len("data") != 1 || r.Str("data", 0, "product_id") != stocked.ID || r.Str("data", 0, "value_rp") != "600000" {
		t.Fatalf("json: %s", r.Body)
	}
	if file := owner.Do("GET", "/api/v1/reports/stock?format=csv", nil); !strings.Contains(file.Body, "600000") {
		t.Fatalf("csv: %s", file.Body)
	}
	if low := owner.Do("GET", "/api/v1/reports/stock?low_stock=true", nil); low.Len("data") != 0 {
		t.Fatalf("barang nonaktif tidak perlu peringatan restok: %s", low.Body)
	}
}
