package purchasing_test

import (
	"testing"

	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/purchasing"
	"github.com/pos/backend/internal/testkit"
)

func line(productUnit, quantity, cost, version string) JSON {
	return JSON{"product_unit_id": productUnit, "quantity": quantity, "acquisition_cost_rp": cost, "expected_inventory_version": version}
}

func transfer(amount string) []JSON {
	return []JSON{{"method": "TRANSFER", "amount_rp": amount, "external_reference": "ref-1"}}
}

func drawer(amount string) []JSON {
	return []JSON{{"method": "CASH", "amount_rp": amount, "cash_source": "REGISTER"}}
}

func reconciled(t *testing.T, a *testkit.App) {
	t.Helper()
	got, err := inventory.Reconcile(a.Ctx(), a.Pool, purchasing.Checks...)
	if err != nil || len(got) != 0 {
		t.Fatalf("rekonsiliasi: %v %v", got, err)
	}
}

func TestPostPurchase(t *testing.T) {
	a := testkit.NewApp(t)
	owner, admin, cashier := a.As("OWNER"), a.As("ADMIN"), a.As("CASHIER")
	coffee := owner.Coffee()
	supplier := admin.Supplier()
	body := JSON{"supplier_id": supplier, "supplier_invoice": "INV-001",
		"items": []JSON{line(coffee.PU[2], "5", "750000", "1")}, "payments": transfer("750000")}

	if r := cashier.Post("/api/v1/purchases", body); r.Status != 403 {
		t.Fatalf("kasir: %d", r.Status)
	}
	key := testkit.Key()
	first := admin.Do("POST", "/api/v1/purchases", body, "Idempotency-Key", key)
	again := admin.Do("POST", "/api/v1/purchases", body, "Idempotency-Key", key)
	if first.Status != 201 || again.Body != first.Body {
		t.Fatalf("post: %d %s | %s", first.Status, first.Body, again.Body)
	}
	if first.Str("data", "number") != "PU-000001" || first.Str("data", "status") != "POSTED" || first.Str("data", "total_rp") != "750000" ||
		first.Str("data", "items", 0, "base_qty") != "500" || first.Str("data", "items", 0, "acquisition_cost_rp") != "750000" ||
		first.Str("data", "affected_inventory_versions", 0, "version") != "2" {
		t.Fatalf("respons: %s", first.Body)
	}
	inv := owner.Do("GET", "/api/v1/inventory/"+coffee.ID, nil)
	if inv.Str("data", "base_qty") != "500" || inv.Str("data", "value_rp") != "750000" || inv.Str("data", "buckets", 0, "quantity") != "5" {
		t.Fatalf("stok: %s", inv.Body)
	}
	var purchases int
	if err := a.Owner.QueryRow(t.Context(), `SELECT count(*) FROM purchases`).Scan(&purchases); err != nil || purchases != 1 {
		t.Fatalf("jumlah: %d %v", purchases, err)
	}
	// Versi usang.
	stale := admin.Post("/api/v1/purchases", body)
	if stale.Status != 409 || stale.Str("error", "code") != "INVENTORY_CHANGED" {
		t.Fatalf("usang: %d %s", stale.Status, stale.Body)
	}
	body["items"] = []JSON{line(coffee.PU[2], "1", "150000", "2")}
	if r := admin.Post("/api/v1/purchases", body); r.Status != 422 || r.Str("error", "code") != "PAYMENT_MISMATCH" {
		t.Fatalf("bayar tidak pas: %d %s", r.Status, r.Body)
	}

	// Snapshot tidak berubah setelah supplier diganti nama.
	admin.Do("PATCH", "/api/v1/suppliers/"+supplier, JSON{"name": "Nama Baru"}, "If-Match", "1")
	detail := admin.Do("GET", "/api/v1/purchases/"+first.Str("data", "id"), nil)
	if detail.Status != 200 || detail.Str("data", "supplier_name") == "Nama Baru" || detail.Str("data", "items", 0, "acquisition_cost_rp") != "750000" ||
		detail.Str("data", "payments", 0, "method") != "TRANSFER" {
		t.Fatalf("detail: %d %s", detail.Status, detail.Body)
	}
	list := admin.Do("GET", "/api/v1/purchases", nil)
	if list.Len("data") != 1 || list.Str("data", 0, "total_rp") != "750000" {
		t.Fatalf("list: %s", list.Body)
	}
	if r := cashier.Do("GET", "/api/v1/purchases/"+first.Str("data", "id"), nil); r.Status != 403 {
		t.Fatalf("kasir lihat biaya: %d", r.Status)
	}
	for _, sql := range []string{`UPDATE purchases SET total_rp=1`, `DELETE FROM purchase_items`, `UPDATE purchase_payments SET amount_rp=1`} {
		if _, err := a.Pool.Exec(a.Ctx(), sql); err == nil {
			t.Errorf("%s harus ditolak", sql)
		}
	}
	reconciled(t, a)
}

func TestPurchaseValidation(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	body, units, cat := owner.ProductSpec("PACKAGED", "GENERAL", "COUNT", []string{"1"}, []string{"100"})
	body["units"].([]JSON)[0]["is_purchasable"] = false
	product := owner.CreateProduct(body, units, cat)
	request := JSON{"supplier_id": owner.Supplier(), "items": []JSON{line(product.PU[0], "1", "100", "1")}, "payments": transfer("100")}
	if r := owner.Post("/api/v1/purchases", request); r.Status != 422 || r.Str("error", "code") != "UNIT_NOT_PURCHASABLE" {
		t.Fatalf("tak purchasable: %d %s", r.Status, r.Body)
	}
	coffee := owner.Coffee()
	for name, items := range map[string][]JSON{
		"pecahan":   {line(coffee.PU[0], "1.5", "100", "1")},
		"nol":       {line(coffee.PU[0], "0", "100", "1")},
		"total nol": {line(coffee.PU[0], "1", "0", "1")},
		"kosong":    {},
	} {
		request["items"] = items
		request["payments"] = transfer("100")
		if name == "total nol" {
			request["payments"] = []JSON{}
		}
		if r := owner.Post("/api/v1/purchases", request); r.Status != 422 {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	// Dua baris produk yang sama, satu gratis (bonus), sah selama total > 0.
	request["items"] = []JSON{line(coffee.PU[0], "10", "1000", "1"), line(coffee.PU[0], "1", "0", "1")}
	request["payments"] = transfer("1000")
	if r := owner.Post("/api/v1/purchases", request); r.Status != 201 {
		t.Fatalf("dua baris: %d %s", r.Status, r.Body)
	}
	reconciled(t, a)
}

func TestPurchaseRejectRecipeProduct(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	recipe := owner.RecipeProduct()
	supplier := owner.Supplier()
	request := JSON{
		"supplier_id": supplier,
		"items":       []JSON{line(recipe.PU[0], "1", "5000", "1")},
		"payments":    transfer("5000"),
	}
	r := owner.Post("/api/v1/purchases", request)
	if r.Status != 422 || r.Str("error", "code") != "VALIDATION_ERROR" ||
		r.Str("error", "details", 0, "field") != "items[0].product_unit_id" {
		t.Fatalf("harus tolak produk RECIPE: %d %s", r.Status, r.Body)
	}
}

func TestCashPurchaseFromDrawer(t *testing.T) {
	a := testkit.NewApp(t)
	owner, admin := a.As("OWNER"), a.As("ADMIN")
	coffee := owner.Coffee()
	supplier := owner.Supplier()
	session := owner.OpenShift(owner.Register(), "100000")
	request := JSON{"supplier_id": supplier, "items": []JSON{line(coffee.PU[2], "1", "150000", "1")},
		"payments": drawer("150000"), "cashier_session_id": session}
	if r := admin.Post("/api/v1/purchases", request); r.Status != 403 {
		t.Fatalf("admin tanpa cashier.open: %d %s", r.Status, r.Body)
	}
	if r := owner.Post("/api/v1/purchases", request); r.Status != 409 || r.Str("error", "code") != "INSUFFICIENT_DRAWER_CASH" {
		t.Fatalf("melebihi laci: %d %s", r.Status, r.Body)
	}
	request["items"] = []JSON{line(coffee.PU[2], "1", "60000", "1")}
	request["payments"] = drawer("60000")
	delete(request, "cashier_session_id")
	if r := owner.Post("/api/v1/purchases", request); r.Status != 422 {
		t.Fatalf("tanpa shift: %d %s", r.Status, r.Body)
	}
	request["cashier_session_id"] = session
	if r := owner.Post("/api/v1/purchases", request); r.Status != 201 || r.Str("data", "cashier_session_id") != session {
		t.Fatalf("dari laci: %d %s", r.Status, r.Body)
	}
	// EXTERNAL tidak mengurangi laci.
	request["items"] = []JSON{line(coffee.PU[2], "1", "500000", "2")}
	request["payments"] = []JSON{{"method": "CASH", "amount_rp": "500000", "cash_source": "EXTERNAL"}}
	delete(request, "cashier_session_id")
	if r := owner.Post("/api/v1/purchases", request); r.Status != 201 {
		t.Fatalf("external: %d %s", r.Status, r.Body)
	}
	if r := owner.Do("GET", "/api/v1/cashier/sessions/current", nil); r.Str("data", "expected_cash_rp") != "40000" {
		t.Fatalf("kas: %s", r.Body)
	}
	owner.CloseShift(session, "40000", "")
	request["items"] = []JSON{line(coffee.PU[2], "1", "1000", "3")}
	request["payments"], request["cashier_session_id"] = drawer("1000"), session
	if r := owner.Post("/api/v1/purchases", request); r.Status != 409 || r.Str("error", "code") != "SHIFT_CLOSED" {
		t.Fatalf("shift tertutup: %d %s", r.Status, r.Body)
	}
	reconciled(t, a)
}
