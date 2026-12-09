package inventory_test

import (
	"sync"
	"testing"

	"github.com/pos/backend/internal/testkit"
)

type JSON = testkit.JSON

func buckets(r testkit.Response) map[string]string {
	out := map[string]string{}
	for i := 0; i < r.Len("data", "buckets"); i++ {
		out[r.Str("data", "buckets", i, "product_unit_id")] = r.Str("data", "buckets", i, "quantity")
	}
	return out
}

func adjust(c *testkit.Client, productUnit, direction, quantity, cost, version string) testkit.Response {
	item := JSON{"product_unit_id": productUnit, "direction": direction, "quantity": quantity, "expected_inventory_version": version}
	if cost != "" {
		item["acquisition_cost_rp"] = cost
	}
	return c.Post("/api/v1/inventory/adjustments", JSON{"reason": "koreksi hitung fisik", "items": []JSON{item}})
}

func TestOpeningAndRead(t *testing.T) {
	a := testkit.NewApp(t)
	owner, admin, cashier := a.As("OWNER"), a.As("ADMIN"), a.As("CASHIER")
	p := owner.Coffee()
	body := JSON{"reason": "stok awal", "items": []JSON{{"product_unit_id": p.PU[2], "quantity": "5",
		"acquisition_cost_rp": "750000", "expected_inventory_version": "1"}}}

	if r := cashier.Post("/api/v1/inventory/openings", body); r.Status != 403 {
		t.Fatalf("kasir: %d", r.Status)
	}
	if r := admin.Do("POST", "/api/v1/inventory/openings", body); r.Status != 422 {
		t.Fatalf("tanpa key: %d %s", r.Status, r.Body)
	}
	key := testkit.Key()
	first := admin.Do("POST", "/api/v1/inventory/openings", body, "Idempotency-Key", key)
	again := admin.Do("POST", "/api/v1/inventory/openings", body, "Idempotency-Key", key)
	if first.Status != 201 || again.Status != 201 || first.Body != again.Body || first.Str("data", "affected_inventory_versions", 0, "version") != "2" {
		t.Fatalf("opening: %d %s | %d %s", first.Status, first.Body, again.Status, again.Body)
	}

	r := owner.Do("GET", "/api/v1/inventory/"+p.ID, nil)
	if r.Str("data", "base_qty") != "500" || r.Str("data", "value_rp") != "750000" || r.Str("data", "average_cost_per_base") != "1500" ||
		buckets(r)[p.PU[2]] != "5" || buckets(r)[p.PU[0]] != "0" || r.Get("data", "low_stock") != false {
		t.Fatalf("detail: %s", r.Body)
	}
	for _, c := range []*testkit.Client{admin, cashier} {
		got := c.Do("GET", "/api/v1/inventory/"+p.ID, nil)
		if got.Status != 200 || got.Get("data", "value_rp") != nil || got.Get("data", "average_cost_per_base") != nil {
			t.Fatalf("biaya bocor: %s", got.Body)
		}
		moves := c.Do("GET", "/api/v1/inventory/"+p.ID+"/movements", nil)
		if moves.Len("data") != 1 || moves.Get("data", 0, "value_delta_rp") != nil || moves.Get("data", 0, "value_after_rp") != nil {
			t.Fatalf("biaya mutasi bocor: %s", moves.Body)
		}
	}
	if m := owner.Do("GET", "/api/v1/inventory/"+p.ID+"/movements", nil); m.Str("data", 0, "value_delta_rp") != "750000" || m.Str("data", 0, "kind") != "OPENING" {
		t.Fatalf("movement: %s", m.Body)
	}

	// Opening kedua ditolak.
	body["items"].([]JSON)[0]["expected_inventory_version"] = "2"
	if r := admin.Post("/api/v1/inventory/openings", body); r.Status != 409 || r.Str("error", "code") != "OPENING_NOT_ALLOWED" {
		t.Fatalf("opening kedua: %d %s", r.Status, r.Body)
	}
	list := cashier.Do("GET", "/api/v1/inventory", nil)
	if list.Status != 200 || list.Len("data") != 1 || list.Str("data", 0, "base_qty") != "500" {
		t.Fatalf("list: %s", list.Body)
	}
	if low := cashier.Do("GET", "/api/v1/inventory?low_stock=true", nil); low.Len("data") != 0 {
		t.Fatalf("low: %s", low.Body)
	}
}

func TestAdjustments(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	p := owner.Coffee()
	owner.Opening(p.ID, p.PU[2], "5", "750000")

	if r := owner.Post("/api/v1/inventory/adjustments", JSON{"items": []JSON{{"product_unit_id": p.PU[2], "direction": "OUT",
		"quantity": "1", "expected_inventory_version": "2"}}}); r.Status != 422 {
		t.Fatalf("tanpa alasan: %d", r.Status)
	}
	for name, r := range map[string]testkit.Response{
		"IN tanpa biaya":   adjust(owner, p.PU[0], "IN", "1", "", "2"),
		"OUT dengan biaya": adjust(owner, p.PU[2], "OUT", "1", "5", "2"),
		"negatif":          adjust(owner, p.PU[2], "OUT", "-1", "", "2"),
		"pecahan":          adjust(owner, p.PU[2], "OUT", "0.5", "", "2"),
	} {
		if r.Status != 422 {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	if r := adjust(owner, p.PU[0], "OUT", "1", "", "2"); r.Status != 409 || r.Str("error", "code") != "PACKAGE_UNAVAILABLE" {
		t.Fatalf("sachet lepas tidak ada: %d %s", r.Status, r.Body)
	}
	if r := adjust(owner, p.PU[2], "OUT", "6", "", "2"); r.Status != 409 || r.Str("error", "code") != "INSUFFICIENT_STOCK" {
		t.Fatalf("lebih dari stok: %d %s", r.Status, r.Body)
	}
	if r := adjust(owner, p.PU[2], "OUT", "1", "", "1"); r.Status != 409 || r.Str("error", "code") != "INVENTORY_CHANGED" {
		t.Fatalf("versi usang: %d %s", r.Status, r.Body)
	}

	// Dua koreksi bersamaan dengan versi sama: tepat satu berhasil.
	var wg sync.WaitGroup
	results := make([]testkit.Response, 2)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = adjust(owner, p.PU[2], "OUT", "1", "", "2")
		}()
	}
	wg.Wait()
	if results[0].Status+results[1].Status != 201+409 {
		t.Fatalf("%d %s | %d %s", results[0].Status, results[0].Body, results[1].Status, results[1].Body)
	}
	r := owner.Do("GET", "/api/v1/inventory/"+p.ID, nil)
	if r.Str("data", "base_qty") != "400" || r.Str("data", "value_rp") != "600000" || r.Str("data", "version") != "3" {
		t.Fatalf("setelah OUT: %s", r.Body)
	}
	if x := adjust(owner, p.PU[0], "IN", "3", "5000", "3"); x.Status != 201 {
		t.Fatalf("IN: %d %s", x.Status, x.Body)
	}
	r = owner.Do("GET", "/api/v1/inventory/"+p.ID, nil)
	if r.Str("data", "base_qty") != "403" || r.Str("data", "value_rp") != "605000" || buckets(r)[p.PU[0]] != "3" {
		t.Fatalf("setelah IN: %s", r.Body)
	}
}

// Satu baris gagal membatalkan seluruh dokumen, termasuk baris yang sah.
func TestFailedAdjustmentRollsBackEverything(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	coffee, rice := owner.Coffee(), owner.Rice()
	owner.Opening(coffee.ID, coffee.PU[2], "5", "750000")
	owner.Opening(rice.ID, rice.PU[0], "1000", "12000")
	r := owner.Post("/api/v1/inventory/adjustments", JSON{"reason": "x", "items": []JSON{
		{"product_unit_id": coffee.PU[2], "direction": "OUT", "quantity": "1", "expected_inventory_version": "2"},
		{"product_unit_id": rice.PU[0], "direction": "OUT", "quantity": "1001", "expected_inventory_version": "2"},
	}})
	if r.Status != 409 || r.Str("error", "code") != "INSUFFICIENT_STOCK" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	var movements, operations, keys int
	if err := a.Owner.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM stock_movements),
		(SELECT count(*) FROM stock_operations), (SELECT count(*) FROM idempotency_keys)`).Scan(&movements, &operations, &keys); err != nil {
		t.Fatal(err)
	}
	got := owner.Do("GET", "/api/v1/inventory/"+coffee.ID, nil)
	if movements != 2 || operations != 2 || keys != 2 || got.Str("data", "base_qty") != "500" || got.Str("data", "version") != "2" {
		t.Fatalf("movements=%d operations=%d keys=%d %s", movements, operations, keys, got.Body)
	}
}

func TestStandaloneUnpack(t *testing.T) {
	a := testkit.NewApp(t)
	owner, cashier := a.As("OWNER"), a.As("CASHIER")
	p := owner.Coffee()
	owner.Opening(p.ID, p.PU[2], "5", "750000")
	step := JSON{"parent_product_unit_id": p.PU[2], "parent_quantity": "1", "child_product_unit_id": p.PU[1], "expected_inventory_version": "2"}
	body := JSON{"reason": "buka untuk display", "confirmed": false, "steps": []JSON{step}}
	if r := cashier.Post("/api/v1/inventory/unpacks", body); r.Status != 422 {
		t.Fatalf("tanpa konfirmasi: %d %s", r.Status, r.Body)
	}
	body["confirmed"] = true
	body["steps"] = []JSON{step, {"parent_product_unit_id": p.PU[1], "parent_quantity": "1", "child_product_unit_id": p.PU[0], "expected_inventory_version": "2"}}
	if r := cashier.Post("/api/v1/inventory/unpacks", body); r.Status != 201 || r.Str("data", "type") != "UNPACK" {
		t.Fatalf("unpack: %d %s", r.Status, r.Body)
	}
	r := owner.Do("GET", "/api/v1/inventory/"+p.ID, nil)
	got := buckets(r)
	if r.Str("data", "base_qty") != "500" || r.Str("data", "value_rp") != "750000" || got[p.PU[2]] != "4" || got[p.PU[1]] != "9" || got[p.PU[0]] != "10" {
		t.Fatalf("%s", r.Body)
	}
	// Tidak ada repack: membuka ke atas ditolak.
	up := JSON{"reason": "x", "confirmed": true, "steps": []JSON{{"parent_product_unit_id": p.PU[0], "parent_quantity": "10",
		"child_product_unit_id": p.PU[1], "expected_inventory_version": "3"}}}
	if r := cashier.Post("/api/v1/inventory/unpacks", up); r.Status != 422 || r.Str("error", "code") != "INVALID_UNPACK_PLAN" {
		t.Fatalf("repack: %d %s", r.Status, r.Body)
	}
}

func TestHistoryLocksStructureAndLedgerIsImmutable(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	p := owner.Coffee()
	owner.Opening(p.ID, p.PU[0], "5", "5000")
	units := p.Body["units"].([]JSON)
	for _, u := range units {
		delete(u, "selling_price_rp")
		delete(u, "barcodes")
	}
	config := JSON{"base_unit_id": p.Units[0], "inventory_mode": "PACKAGED", "units": units[:2],
		"packaging_edges": p.Body["packaging_edges"].([]JSON)[:1]}
	if r := owner.Do("PUT", "/api/v1/products/"+p.ID+"/unit-configuration", config, "If-Match", "1"); r.Status != 409 {
		t.Fatalf("buang unit setelah mutasi: %d %s", r.Status, r.Body)
	}
	units[0]["is_active"] = false
	config["units"], config["packaging_edges"] = units, p.Body["packaging_edges"]
	if r := owner.Do("PUT", "/api/v1/products/"+p.ID+"/unit-configuration", config, "If-Match", "1"); r.Status != 409 {
		t.Fatalf("nonaktifkan unit ber-stok: %d %s", r.Status, r.Body)
	}
	if r := owner.Do("PATCH", "/api/v1/products/"+p.ID+"/units/"+p.PU[0]+"/price",
		JSON{"selling_price_rp": "2500", "reason": "naik"}, "If-Match", "1"); r.Status != 200 {
		t.Fatalf("harga tetap bisa diubah: %d %s", r.Status, r.Body)
	}
	for _, sql := range []string{`UPDATE stock_movements SET base_delta=0`, `DELETE FROM stock_movements`,
		`UPDATE stock_operations SET reason='x'`, `DELETE FROM stock_operation_items`} {
		if _, err := a.Pool.Exec(a.Ctx(), sql); err == nil {
			t.Errorf("%s harus ditolak", sql)
		}
	}
	// Bucket yang tidak sama dengan saldo dasar ditolak saat commit.
	if _, err := a.Pool.Exec(a.Ctx(), `UPDATE inventory_buckets SET quantity=quantity+1 WHERE product_id=$1`, p.ID); err == nil {
		t.Error("bucket tidak konsisten diterima")
	}
}

func TestOpeningRejectRecipe(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	p := owner.RecipeProduct()
	ver := owner.InventoryVersion(p.ID)
	r := owner.Post("/api/v1/inventory/openings", JSON{"reason": "stok awal", "items": []JSON{{
		"product_unit_id": p.PU[0], "quantity": "1", "acquisition_cost_rp": "5000",
		"expected_inventory_version": ver,
	}}})
	if r.Status != 422 || r.Str("error", "code") != "RECIPE_PRODUCT" {
		t.Fatalf("RECIPE harus ditolak: got %d %s", r.Status, r.Body)
	}
}

func TestStockOpRejectRecipe(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	p := owner.RecipeProduct()
	ver := owner.InventoryVersion(p.ID)
	r := adjust(owner, p.PU[0], "IN", "1", "5000", ver)
	if r.Status != 422 {
		t.Fatalf("RECIPE harus ditolak: got %d %s", r.Status, r.Body)
	}
}

func TestRestrictedUnpackCannotReachProhibitedUnit(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	body, units, cat := owner.ProductSpec("PACKAGED", "TOBACCO", "COUNT", []string{"1", "10"}, []string{"3000", "30000"})
	body["units"].([]JSON)[0]["restricted_packaging_code"] = "STICK"
	body["units"].([]JSON)[1]["restricted_packaging_code"] = "PACK"
	p := owner.CreateProduct(body, units, cat)
	owner.Opening(p.ID, p.PU[1], "2", "40000")
	r := owner.Post("/api/v1/inventory/unpacks", JSON{"reason": "x", "confirmed": true, "steps": []JSON{{
		"parent_product_unit_id": p.PU[1], "parent_quantity": "1", "child_product_unit_id": p.PU[0], "expected_inventory_version": "2"}}})
	if r.Status != 422 || r.Str("error", "code") != "RESTRICTED_SALE" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}
