package purchasing_test

import (
	"testing"

	"github.com/pos/backend/internal/testkit"
)

type JSON = testkit.JSON

func TestSuppliers(t *testing.T) {
	a := testkit.NewApp(t)
	admin, cashier := a.As("ADMIN"), a.As("CASHIER")
	r := admin.Do("POST", "/api/v1/suppliers", JSON{"name": " PT Sumber ", "phone": "0812", "address": "Jl. A"})
	if r.Status != 201 || r.Str("data", "name") != "PT Sumber" || r.Get("data", "is_active") != true {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	id := r.Str("data", "id")
	if x := cashier.Do("GET", "/api/v1/suppliers", nil); x.Status != 403 {
		t.Fatalf("kasir: %d", x.Status)
	}
	p := admin.Do("PATCH", "/api/v1/suppliers/"+id, JSON{"is_active": false, "phone": ""}, "If-Match", "1")
	if p.Status != 200 || p.Get("data", "is_active") != false || p.Str("data", "phone") != "" || p.Str("data", "address") != "Jl. A" {
		t.Fatalf("patch: %d %s", p.Status, p.Body)
	}
	if l := admin.Do("GET", "/api/v1/suppliers", nil); l.Len("data") != 1 {
		t.Fatalf("list: %s", l.Body)
	}
}
