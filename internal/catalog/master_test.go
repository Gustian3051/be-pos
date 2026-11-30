package catalog_test

import (
	"testing"

	"github.com/pos/backend/internal/testkit"
)

func TestMasterCrudAndCursor(t *testing.T) {
	a := testkit.NewApp(t)
	admin, cashier := a.As("ADMIN"), a.As("CASHIER")
	for _, name := range []string{"minuman", "Bumbu", "Sembako"} {
		if r := admin.Do("POST", "/api/v1/categories", map[string]any{"name": name, "regulatory_class": "GENERAL"}); r.Status != 201 {
			t.Fatalf("create %s: %d %s", name, r.Status, r.Body)
		}
	}
	if r := admin.Do("POST", "/api/v1/categories", map[string]any{"name": "  BUMBU ", "regulatory_class": "GENERAL"}); r.Status != 409 {
		t.Fatalf("duplikat beda huruf: %d %s", r.Status, r.Body)
	}
	if r := admin.Do("POST", "/api/v1/categories", map[string]any{"name": "X", "regulatory_class": "BEBAS"}); r.Status != 422 {
		t.Fatalf("klasifikasi: %d", r.Status)
	}

	first := cashier.Do("GET", "/api/v1/categories?limit=2", nil)
	if first.Status != 200 || first.Str("data", 0, "name") != "Bumbu" || first.Str("data", 1, "name") != "minuman" {
		t.Fatalf("halaman 1: %d %s", first.Status, first.Body)
	}
	second := cashier.Do("GET", "/api/v1/categories?limit=2&cursor="+first.Str("meta", "next_cursor"), nil)
	if second.Len("data") != 1 || second.Str("data", 0, "name") != "Sembako" || second.Get("meta", "next_cursor") != nil {
		t.Fatalf("halaman 2: %s", second.Body)
	}
	if r := cashier.Do("POST", "/api/v1/brands", map[string]any{"name": "A"}); r.Status != 403 {
		t.Fatalf("kasir tulis: %d", r.Status)
	}

	brand := admin.Do("POST", "/api/v1/brands", map[string]any{"name": "Merek A"})
	patched := admin.Do("PATCH", "/api/v1/brands/"+brand.Str("data", "id"), map[string]any{"is_active": false}, "If-Match", "1")
	if brand.Status != 201 || patched.Status != 200 || patched.Get("data", "is_active") != false || patched.Str("data", "version") != "2" {
		t.Fatalf("brand: %s | %s", brand.Body, patched.Body)
	}

	unit := admin.Do("POST", "/api/v1/units", map[string]any{"name": "Gram", "symbol": "g", "dimension": "MASS"})
	if unit.Status != 201 {
		t.Fatalf("unit: %d %s", unit.Status, unit.Body)
	}
	if r := admin.Do("POST", "/api/v1/units", map[string]any{"name": "Lain", "symbol": "G", "dimension": "MASS"}); r.Status != 409 {
		t.Fatalf("simbol duplikat: %d %s", r.Status, r.Body)
	}
	if r := admin.Do("PATCH", "/api/v1/units/"+unit.Str("data", "id"), map[string]any{"name": "gram"}, "If-Match", "1"); r.Status != 200 {
		t.Fatalf("ubah unit: %d %s", r.Status, r.Body)
	}
}

func TestClassificationChangeNeedsCompliance(t *testing.T) {
	a := testkit.NewApp(t)
	admin, owner := a.As("ADMIN"), a.As("OWNER")
	cat := admin.Do("POST", "/api/v1/categories", map[string]any{"name": "Rokok", "regulatory_class": "TOBACCO"})
	path := "/api/v1/categories/" + cat.Str("data", "id")
	change := map[string]any{"regulatory_class": "GENERAL"}
	if r := admin.Do("PATCH", path, change, "If-Match", "1"); r.Status != 403 {
		t.Fatalf("admin: %d %s", r.Status, r.Body)
	}
	if r := admin.Do("PATCH", path, map[string]any{"name": "Rokok kretek"}, "If-Match", "1"); r.Status != 200 {
		t.Fatalf("admin ubah nama: %d %s", r.Status, r.Body)
	}
	if r := owner.Do("PATCH", path, change, "If-Match", "2"); r.Status != 200 || r.Str("data", "regulatory_class") != "GENERAL" {
		t.Fatalf("owner: %d %s", r.Status, r.Body)
	}
}
