package settings_test

import (
	"testing"

	"github.com/pos/backend/internal/testkit"
)

func TestStoreAndCompliance(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")

	store := owner.Do("GET", "/api/v1/settings/store", nil)
	if store.Status != 200 || store.Str("data", "timezone") != "Asia/Jakarta" || store.Header.Get("ETag") != `"1"` {
		t.Fatalf("store %d %s", store.Status, store.Body)
	}
	for _, role := range []string{"ADMIN", "CASHIER"} {
		if r := a.As(role).Do("GET", "/api/v1/settings/store", nil); r.Status != 403 {
			t.Errorf("%s baca settings: %d", role, r.Status)
		}
	}

	review := map[string]any{"restricted_sales_eligible": true, "reason": "lokasi sudah ditinjau"}
	if r := owner.Do("PATCH", "/api/v1/settings/compliance", review); r.Status != 428 {
		t.Fatalf("tanpa If-Match %d", r.Status)
	}
	if r := owner.Do("PATCH", "/api/v1/settings/compliance", map[string]any{"restricted_sales_eligible": true}, "If-Match", "1"); r.Status != 422 {
		t.Fatalf("tanpa alasan %d %s", r.Status, r.Body)
	}
	r := owner.Do("PATCH", "/api/v1/settings/compliance", review, "If-Match", "1")
	if r.Status != 200 || r.Get("data", "restricted_sales_eligible") != true || r.Str("data", "policy_version") != "2" ||
		r.Get("data", "policy_reviewed_at") == nil {
		t.Fatalf("review %d %s", r.Status, r.Body)
	}
	if r := owner.Do("PATCH", "/api/v1/settings/store", map[string]any{"name": "Toko Uji"}, "If-Match", "1"); r.Status != 412 {
		t.Fatalf("versi usang %d", r.Status)
	}
	r = owner.Do("PATCH", "/api/v1/settings/store", map[string]any{"name": "Toko Uji"}, "If-Match", "2")
	if r.Status != 200 {
		t.Fatalf("ubah nama %d %s", r.Status, r.Body)
	}
	if got := owner.Do("GET", "/api/v1/settings/compliance", nil); got.Get("data", "restricted_sales_eligible") != true {
		t.Fatalf("ubah nama tidak boleh mencabut kelayakan: %s", got.Body)
	}
	r = owner.Do("PATCH", "/api/v1/settings/store", map[string]any{"address": "Jl. Baru 1"}, "If-Match", "3")
	if r.Status != 200 {
		t.Fatalf("ubah alamat %d %s", r.Status, r.Body)
	}
	got := owner.Do("GET", "/api/v1/settings/compliance", nil)
	if got.Get("data", "restricted_sales_eligible") != false || got.Str("data", "policy_version") != "3" {
		t.Fatalf("alamat berubah harus mencabut kelayakan: %s", got.Body)
	}
	if r := owner.Do("PATCH", "/api/v1/settings/store", map[string]any{"timezone": "Mars/Olympus"}, "If-Match", "4"); r.Status != 422 {
		t.Fatalf("timezone %d", r.Status)
	}
}

func TestRegisters(t *testing.T) {
	a := testkit.NewApp(t)
	owner, cashier := a.As("OWNER"), a.As("CASHIER")
	r := owner.Do("POST", "/api/v1/registers", map[string]any{"code": " k1 ", "name": "Kasir 1", "is_active": true})
	if r.Status != 201 || r.Str("data", "code") != "K1" {
		t.Fatalf("create %d %s", r.Status, r.Body)
	}
	id := r.Str("data", "id")
	if d := owner.Do("POST", "/api/v1/registers", map[string]any{"code": "K1", "name": "Dobel"}); d.Status != 409 || d.Str("error", "code") != "DUPLICATE_CODE" {
		t.Fatalf("duplikat %d %s", d.Status, d.Body)
	}
	if l := cashier.Do("GET", "/api/v1/registers", nil); l.Status != 200 || l.Len("data") != 1 {
		t.Fatalf("kasir list %d %s", l.Status, l.Body)
	}
	if w := cashier.Do("POST", "/api/v1/registers", map[string]any{"code": "K2", "name": "x"}); w.Status != 403 {
		t.Fatalf("kasir buat %d", w.Status)
	}
	p := owner.Do("PATCH", "/api/v1/registers/"+id, map[string]any{"is_active": false}, "If-Match", "1")
	if p.Status != 200 || p.Get("data", "is_active") != false || p.Header.Get("ETag") != `"2"` {
		t.Fatalf("patch %d %s", p.Status, p.Body)
	}
}
