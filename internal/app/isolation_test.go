package app_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/pos/backend/internal/testkit"
)

type J = testkit.JSON

// victim adalah usaha berisi satu dari setiap jenis data, dengan penanda yang
// tidak boleh pernah muncul pada jawaban untuk usaha lain.
type victim struct {
	app                                    *testkit.App
	shop                                   testkit.Shop
	coffee                                 testkit.Product
	brand, barcode, supplier, register     string
	purchase, purchaseItem, sale, saleItem string
	entry, productionOrder                 string
}

const marker = "RAHASIAB"

func newVictim(t *testing.T, a *testkit.App) victim {
	t.Helper()
	v := victim{app: a, shop: testkit.NewShop(a)}
	owner := v.shop.Owner
	body, units, category := owner.ProductSpec("PACKAGED", "GENERAL", "COUNT", []string{"1", "10", "100"}, []string{"7771", "77710", "777100"})
	body["name"], body["sku"] = marker+" Kopi", marker+"-SKU"
	v.brand = owner.Create("/api/v1/brands", J{"name": marker + " Merek"})
	body["brand_id"] = v.brand
	v.coffee = owner.CreateProduct(body, units, category)
	must := func(r testkit.Response) testkit.Response {
		t.Helper()
		if r.Status != 201 && r.Status != 200 {
			t.Fatalf("siapkan: %d %s", r.Status, r.Body)
		}
		return r
	}
	v.barcode = must(owner.Do("POST", "/api/v1/products/"+v.coffee.ID+"/units/"+v.coffee.PU[0]+"/barcodes", J{"barcode": "7770000000001"})).Str("data", "id")
	owner.Opening(v.coffee.ID, v.coffee.PU[2], "5", "777000")
	v.supplier = owner.Create("/api/v1/suppliers", J{"name": marker + " Supplier"})
	bought := must(owner.Post("/api/v1/purchases", J{"supplier_id": v.supplier, "supplier_invoice": marker + "-FAK",
		"items":    []J{{"product_unit_id": v.coffee.PU[2], "quantity": "2", "acquisition_cost_rp": "300000", "expected_inventory_version": owner.InventoryVersion(v.coffee.ID)}},
		"payments": []J{{"method": "TRANSFER", "amount_rp": "300000", "external_reference": marker}}}))
	v.purchase, v.purchaseItem = bought.Str("data", "id"), bought.Str("data", "items", 0, "id")
	v.sale = must(v.shop.Sell(testkit.Line{Unit: v.coffee.PU[2], Qty: "1"})).Str("data", "id")
	v.saleItem = must(owner.Do("GET", "/api/v1/sales/"+v.sale, nil)).Str("data", "items", 0, "id")
	v.entry = must(owner.Post("/api/v1/cash-entries", J{"cashier_session_id": v.shop.Shift, "kind": "EXPENSE", "amount_rp": "7777", "note": marker})).Str("data", "id")
	v.register = must(owner.Do("GET", "/api/v1/cashier/sessions/"+v.shop.Shift, nil)).Str("data", "register_id")
	// POOL product met resep en productieorder voor isolatietests.
	setup := owner.RecipeProductionSetup()
	prod := must(owner.Post("/api/v1/production-orders", J{
		"product_unit_id": setup.Produced.PU[0],
		"quantity":        "1",
		"produced_at":     "2026-01-01T00:00:00Z",
	}))
	v.productionOrder = prod.Str("data", "id")
	return v
}

func (v victim) ids() []string {
	out := []string{v.app.Scope.Business.String(), v.app.Scope.Outlet.String(), v.app.Code, v.coffee.ID, v.coffee.Category, v.brand, v.barcode,
		v.supplier, v.register, v.purchase, v.purchaseItem, v.sale, v.saleItem, v.entry, v.productionOrder, v.shop.Shift,
		v.shop.Owner.UserID.String(), v.shop.Cashier.UserID.String()}
	return append(append(out, v.coffee.PU...), v.coffee.Units...)
}

// fingerprint merangkum seluruh baris milik satu usaha, di semua tabel.
func fingerprint(t *testing.T, a *testkit.App) string {
	t.Helper()
	rows, err := a.Owner.Query(t.Context(), `SELECT table_name FROM information_schema.columns
		WHERE table_schema='public' AND column_name='business_id' AND table_name <> 'auth_sessions' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	var out strings.Builder
	for _, table := range tables {
		var summary string
		if err := a.Owner.QueryRow(t.Context(), `SELECT count(*) || ':' || md5(coalesce(string_agg(x::text, ',' ORDER BY x::text),''))
			FROM `+table+` x WHERE business_id=$1`, a.Scope.Business).Scan(&summary); err != nil {
			t.Fatal(err)
		}
		out.WriteString(table + "=" + summary + "\n")
	}
	return out.String()
}

func two(t *testing.T) (attacker testkit.Shop, v victim) {
	t.Helper()
	a := testkit.NewApp(t)
	v = newVictim(t, a.NewBusiness())
	return testkit.NewShop(a), v
}

// Setiap route ber-parameter: ID usaha lain dijawab persis seperti ID yang
// tidak ada, dan tidak mengubah apa pun.
func TestForeignIDsInPathBehaveLikeMissing(t *testing.T) {
	attacker, v := two(t)
	productUnit := map[string]string{"id": v.coffee.ID, "unitId": v.coffee.PU[0]}
	params := map[string]map[string]string{
		"/api/v1/users/:id":                                {"id": v.shop.Cashier.UserID.String()},
		"/api/v1/users/:id/reset-password":                 {"id": v.shop.Cashier.UserID.String()},
		"/api/v1/registers/:id":                            {"id": v.register},
		"/api/v1/categories/:id":                           {"id": v.coffee.Category},
		"/api/v1/brands/:id":                               {"id": v.brand},
		"/api/v1/units/:id":                                {"id": v.coffee.Units[0]},
		"/api/v1/products/:id":                             {"id": v.coffee.ID},
		"/api/v1/products/:id/unit-configuration":          {"id": v.coffee.ID},
		"/api/v1/products/:id/units/:unitId/price":         productUnit,
		"/api/v1/products/:id/units/:unitId/price-history": productUnit,
		"/api/v1/products/:id/units/:unitId/barcodes":      productUnit,
		"/api/v1/barcodes/:id":                             {"id": v.barcode},
		"/api/v1/inventory/:productId":                     {"productId": v.coffee.ID},
		"/api/v1/inventory/:productId/movements":           {"productId": v.coffee.ID},
		"/api/v1/suppliers/:id":                            {"id": v.supplier},
		"/api/v1/purchases/:id":                            {"id": v.purchase},
		"/api/v1/purchases/:id/returns":                    {"id": v.purchase},
		"/api/v1/purchases/:id/returns/preview":            {"id": v.purchase},
		"/api/v1/purchases/:id/corrections":                {"id": v.purchase},
		"/api/v1/purchases/:id/corrections/preview":        {"id": v.purchase},
		"/api/v1/cashier/sessions/:id":                     {"id": v.shop.Shift},
		"/api/v1/cashier/sessions/:id/close":               {"id": v.shop.Shift},
		"/api/v1/sales/:id":                                {"id": v.sale},
		"/api/v1/sales/:id/receipt":                        {"id": v.sale},
		"/api/v1/sales/:id/returns":                        {"id": v.sale},
		"/api/v1/sales/:id/returns/preview":                {"id": v.sale},
		"/api/v1/cash-entries/:id/reverse":                 {"id": v.entry},
		"/api/v1/products/:id/recipe":                       {"id": v.coffee.ID},
		"/api/v1/production-orders/:id":                     {"id": v.productionOrder},
	}
	// Badan yang sah bentuknya, agar permintaan sampai ke pencarian data.
	bodies := map[string]any{
		"PATCH /api/v1/users/:id":                          J{"display_name": "Diambil"},
		"POST /api/v1/users/:id/reset-password":            J{"new_password": "password-baru-123"},
		"PATCH /api/v1/registers/:id":                      J{"name": "Diambil"},
		"PATCH /api/v1/categories/:id":                     J{"name": "Diambil"},
		"PATCH /api/v1/brands/:id":                         J{"name": "Diambil"},
		"PATCH /api/v1/units/:id":                          J{"name": "Diambil"},
		"PATCH /api/v1/products/:id":                       J{"name": "Diambil"},
		"PUT /api/v1/products/:id/unit-configuration":      v.coffee.Body,
		"PATCH /api/v1/products/:id/units/:unitId/price":   J{"selling_price_rp": "1", "reason": "x"},
		"POST /api/v1/products/:id/units/:unitId/barcodes": J{"barcode": "123456"},
		"PATCH /api/v1/barcodes/:id":                       J{"is_active": false},
		"PATCH /api/v1/suppliers/:id":                      J{"name": "Diambil"},
		"POST /api/v1/purchases/:id/returns/preview":       J{"items": []J{{"purchase_item_id": v.purchaseItem, "quantity": "1"}}},
		"POST /api/v1/purchases/:id/returns": J{"reason": "x", "expected_refund_rp": "150000",
			"items": []J{{"purchase_item_id": v.purchaseItem, "quantity": "1"}}, "payments": []J{{"method": "TRANSFER", "amount_rp": "150000", "external_reference": "x"}}},
		"POST /api/v1/purchases/:id/corrections/preview": J{"items": []J{{"purchase_item_id": v.purchaseItem, "new_cost_rp": "1", "expected_cost_rp": "300000"}}},
		"POST /api/v1/purchases/:id/corrections": J{"reason": "x", "settlement": "EXTERNAL",
			"items": []J{{"purchase_item_id": v.purchaseItem, "new_cost_rp": "1", "expected_cost_rp": "300000"}}},
		"POST /api/v1/cashier/sessions/:id/close": J{"actual_cash_rp": "1", "close_note": "x"},
		"POST /api/v1/sales/:id/returns/preview":  J{"items": []J{{"sale_item_id": v.saleItem, "quantity": "1", "condition": "SELLABLE"}}},
		"POST /api/v1/sales/:id/returns": J{"reason": "x", "expected_total_rp": "777100",
			"items": []J{{"sale_item_id": v.saleItem, "quantity": "1", "condition": "SELLABLE"}}, "payments": []J{{"method": "QRIS", "amount_rp": "777100", "external_reference": "x"}}},
		"POST /api/v1/cash-entries/:id/reverse":  J{"note": "x"},
		"PUT /api/v1/products/:id/recipe":        J{"lines": []J{}},
	}
	before := fingerprint(t, v.app)
	for _, route := range attacker.App.Router.Routes() {
		if !strings.HasPrefix(route.Path, "/api/v1/") || !strings.Contains(route.Path, ":") {
			continue
		}
		values, ok := params[route.Path]
		if !ok {
			t.Errorf("route ber-parameter tanpa kasus pemisahan: %s %s", route.Method, route.Path)
			continue
		}
		fill := func(foreign bool) string {
			path := route.Path
			for name, id := range values {
				if !foreign {
					id = uuid.NewString()
				}
				path = strings.Replace(path, ":"+name, id, 1)
			}
			return path
		}
		call := func(path string) testkit.Response {
			return attacker.Owner.Do(route.Method, path, bodies[route.Method+" "+route.Path], "If-Match", "1", "Idempotency-Key", testkit.Key())
		}
		got, missing := call(fill(true)), call(fill(false))
		// Kartu stok dan resep yang tidak ada memang daftar kosong, bukan 404.
		empty := got.Status == 200 && got.Len("data") == 0 && missing.Len("data") == 0 &&
			(route.Path == "/api/v1/inventory/:productId/movements" || route.Path == "/api/v1/products/:id/recipe")
		// Kontrol: pemiliknya sendiri bisa membuka, jadi alamat dan ID kasusnya benar.
		if route.Method == "GET" {
			if mine := v.shop.Owner.Do("GET", fill(true), nil); mine.Status != 200 {
				t.Errorf("kontrol GET %s oleh pemilik: %d %s", route.Path, mine.Status, mine.Body)
			}
		}
		if (got.Status < 400 && !empty) || got.Status != missing.Status || got.Str("error", "code") != missing.Str("error", "code") {
			t.Errorf("%s %s: usaha lain %d %q, tidak ada %d %q\n%s", route.Method, route.Path,
				got.Status, got.Str("error", "code"), missing.Status, missing.Str("error", "code"), got.Body)
		}
		if route.Method == "GET" && got.Status != 404 && !empty {
			t.Errorf("GET %s: %d", route.Path, got.Status)
		}
	}
	if after := fingerprint(t, v.app); after != before {
		t.Errorf("data usaha lain berubah:\n%s\n---\n%s", before, after)
	}
	// Kontrol: sidik jari memang berubah bila pemiliknya mengubah sesuatu.
	if r := v.shop.Owner.Do("PATCH", "/api/v1/suppliers/"+v.supplier, J{"name": "Ganti"}, "If-Match", "1"); r.Status != 200 || fingerprint(t, v.app) == before {
		t.Errorf("kontrol sidik jari: %d %s", r.Status, r.Body)
	}
}

// Daftar, laporan, CSV dan pencarian tidak pernah memuat milik usaha lain.
func TestListsAndReportsNeverShowOtherBusinesses(t *testing.T) {
	attacker, v := two(t)
	today := attacker.App.Clock.Now().Format("2006-01-02")
	span := "?from=2026-01-01&to=" + today
	queries := map[string][]string{
		"/api/v1/auth/me": {""}, "/api/v1/users": {""}, "/api/v1/roles": {""},
		"/api/v1/settings/store": {""}, "/api/v1/settings/compliance": {""}, "/api/v1/registers": {""},
		"/api/v1/categories": {""}, "/api/v1/brands": {""}, "/api/v1/units": {""},
		"/api/v1/products":                 {"", "?search=" + marker, "?category_id=" + v.coffee.Category, "?sellable=true"},
		"/api/v1/products/lookup":          {"?barcode=7770000000001"},
		"/api/v1/inventory":                {"", "?search=" + marker, "?product_id=" + v.coffee.ID, "?low_stock=true"},
		"/api/v1/suppliers":                {""},
		"/api/v1/purchases":                {"", "?search=" + marker, "?supplier_id=" + v.supplier},
		"/api/v1/sales":                    {"", "?search=SL", "?cashier_session_id=" + v.shop.Shift},
		"/api/v1/cashier/sessions/current": {""}, "/api/v1/cashier/sessions/open": {""},
		"/api/v1/cash-entries":             {"?cashier_session_id=" + v.shop.Shift},
		"/api/v1/reports/sales":            {span, span + "&format=csv"},
		"/api/v1/reports/profit":           {span, span + "&format=csv"},
		"/api/v1/reports/stock":            {"", "?format=csv", "?low_stock=true"},
		"/api/v1/reports/shifts":           {"", "?format=csv"},
		"/api/v1/audit-logs":               {"", "?entity_type=sale&entity_id=" + v.sale},
		"/api/v1/products/import/template": {""},
		"/api/v1/production-orders":        {""},
	}
	secrets := append(v.ids(), marker, "7770000000001", "7777", "777100")
	for _, route := range attacker.App.Router.Routes() {
		if route.Method != "GET" || !strings.HasPrefix(route.Path, "/api/v1/") || strings.Contains(route.Path, ":") {
			continue
		}
		list, ok := queries[route.Path]
		if !ok {
			t.Errorf("route daftar tanpa kasus pemisahan: %s", route.Path)
			continue
		}
		for _, query := range list {
			r := attacker.Owner.Do("GET", route.Path+query, nil)
			if r.Status >= 500 {
				t.Errorf("%s%s: %d", route.Path, query, r.Status)
			}
			if route.Path == "/api/v1/products/import/template" {
				continue
			}
			for _, secret := range secrets {
				// Parameter yang dikirim penyerang boleh dipantulkan galat.
				if r.Status < 400 && strings.Contains(r.Body, secret) {
					t.Errorf("%s%s memuat %q", route.Path, query, secret)
				}
			}
		}
	}
	// Kontrol: penanda yang sama memang tampak bagi pemiliknya.
	for path, secret := range map[string]string{
		"/api/v1/products": marker, "/api/v1/suppliers": marker, "/api/v1/sales": v.sale,
		"/api/v1/purchases": v.purchase, "/api/v1/audit-logs": v.sale, "/api/v1/reports/profit" + span: "7777",
	} {
		if r := v.shop.Owner.Do("GET", path, nil); !strings.Contains(r.Body, secret) {
			t.Errorf("kontrol %s tidak memuat %q: %s", path, secret, r.Body)
		}
	}
	sales := attacker.Owner.Do("GET", "/api/v1/reports/sales"+span, nil)
	profit := attacker.Owner.Do("GET", "/api/v1/reports/profit"+span, nil)
	if sales.Str("data", "total_rp") != "0" || profit.Str("data", "net_after_rp") != "0" {
		t.Errorf("laporan: %s %s", sales.Body, profit.Body)
	}
}

// ID usaha lain di badan permintaan ditolak; tidak ada rujukan silang.
func TestForeignIDsInBodiesAreRejected(t *testing.T) {
	attacker, v := two(t)
	own := attacker.Owner
	mine := own.Coffee()
	own.Opening(mine.ID, mine.PU[2], "5", "750000")
	supplier := own.Supplier()
	bought := own.Post("/api/v1/purchases", J{"supplier_id": supplier,
		"items":    []J{{"product_unit_id": mine.PU[2], "quantity": "1", "acquisition_cost_rp": "150000", "expected_inventory_version": own.InventoryVersion(mine.ID)}},
		"payments": []J{{"method": "TRANSFER", "amount_rp": "150000", "external_reference": "r"}}})
	purchase := bought.Str("data", "id")
	sale := attacker.Sell(testkit.Line{Unit: mine.PU[0], Qty: "1"}).Str("data", "id")
	if purchase == "" || sale == "" {
		t.Fatalf("siapkan: %s", bought.Body)
	}
	with := func(key string, value any) J {
		body, _, _ := own.ProductSpec("PACKAGED", "GENERAL", "COUNT", []string{"1"}, []string{"1000"})
		body[key] = value
		return body
	}
	foreignUnit := with("name", "x")
	foreignUnit["units"].([]J)[0]["unit_id"] = v.coffee.Units[0]
	foreignUnit["base_unit_id"] = v.coffee.Units[0]
	line := func(unit string) []J {
		return []J{{"product_unit_id": unit, "quantity": "1", "acquisition_cost_rp": "1000", "expected_inventory_version": "1"}}
	}
	transfer := []J{{"method": "TRANSFER", "amount_rp": "1000", "external_reference": "r"}}
	// Route yang mengubah data tanpa ID usaha lain untuk dicoba.
	exempt := map[string]bool{
		"POST /api/v1/auth/login": true, "POST /api/v1/auth/logout": true, "POST /api/v1/auth/change-password": true,
		"POST /api/v1/users": true, "POST /api/v1/registers": true, "POST /api/v1/categories": true, "POST /api/v1/brands": true,
		"POST /api/v1/units": true, "POST /api/v1/suppliers": true, "PATCH /api/v1/settings/store": true,
		"PATCH /api/v1/settings/compliance": true, "POST /api/v1/products/import": true, "POST /api/v1/products/import/check": true,
	}
	covered := map[string]bool{"POST /api/v1/sales/quote": true, "POST /api/v1/sales": true}
	for _, c := range []string{"POST /api/v1/products", "POST /api/v1/inventory/openings", "POST /api/v1/inventory/adjustments",
		"POST /api/v1/inventory/unpacks", "POST /api/v1/purchases", "POST /api/v1/cash-entries", "POST /api/v1/cashier/sessions",
		"POST /api/v1/production-orders"} {
		covered[c] = true
	}
	for _, route := range attacker.App.Router.Routes() {
		key := route.Method + " " + route.Path
		if route.Method != "GET" && strings.HasPrefix(route.Path, "/api/v1/") && !strings.Contains(route.Path, ":") && !exempt[key] && !covered[key] {
			t.Errorf("route tanpa kasus pemisahan badan: %s", key)
		}
	}
	before := fingerprint(t, v.app)
	for name, c := range map[string]struct {
		method, path string
		body         any
	}{
		"produk kategori":      {"POST", "/api/v1/products", with("category_id", v.coffee.Category)},
		"produk merek":         {"POST", "/api/v1/products", with("brand_id", v.brand)},
		"produk satuan":        {"POST", "/api/v1/products", foreignUnit},
		"ubah ke kategori":     {"PATCH", "/api/v1/products/" + mine.ID, J{"category_id": v.coffee.Category}},
		"ubah ke merek":        {"PATCH", "/api/v1/products/" + mine.ID, J{"brand_id": v.brand}},
		"stok awal":            {"POST", "/api/v1/inventory/openings", J{"reason": "x", "items": line(v.coffee.PU[0])}},
		"koreksi stok":         {"POST", "/api/v1/inventory/adjustments", J{"reason": "x", "items": []J{{"product_unit_id": v.coffee.PU[2], "direction": "OUT", "quantity": "1", "expected_inventory_version": "3"}}}},
		"buka kemasan":         {"POST", "/api/v1/inventory/unpacks", J{"reason": "x", "confirmed": true, "steps": []J{{"parent_product_unit_id": v.coffee.PU[2], "parent_quantity": "1", "child_product_unit_id": v.coffee.PU[1], "expected_inventory_version": "3"}}}},
		"beli dari supplier":   {"POST", "/api/v1/purchases", J{"supplier_id": v.supplier, "items": line(mine.PU[0]), "payments": transfer}},
		"beli barang":          {"POST", "/api/v1/purchases", J{"supplier_id": supplier, "items": line(v.coffee.PU[0]), "payments": transfer}},
		"beli dari laci":       {"POST", "/api/v1/purchases", J{"supplier_id": supplier, "items": line(mine.PU[0]), "cashier_session_id": v.shop.Shift, "payments": []J{{"method": "CASH", "amount_rp": "1000", "cash_source": "REGISTER"}}}},
		"kas":                  {"POST", "/api/v1/cash-entries", J{"cashier_session_id": v.shop.Shift, "kind": "EXPENSE", "amount_rp": "1", "note": "x"}},
		"buka shift":           {"POST", "/api/v1/cashier/sessions", J{"register_id": v.register, "opening_cash_rp": "1"}},
		"retur baris lain":     {"POST", "/api/v1/sales/" + sale + "/returns", J{"reason": "x", "expected_total_rp": "1", "items": []J{{"sale_item_id": v.saleItem, "quantity": "1", "condition": "SELLABLE"}}, "payments": []J{}}},
		"retur laci lain":      {"POST", "/api/v1/sales/" + sale + "/returns", J{"reason": "x", "expected_total_rp": "2000", "cashier_session_id": v.shop.Shift, "items": []J{}, "payments": []J{}}},
		"retur supplier baris": {"POST", "/api/v1/purchases/" + purchase + "/returns", J{"reason": "x", "expected_refund_rp": "1", "items": []J{{"purchase_item_id": v.purchaseItem, "quantity": "1"}}, "payments": []J{}}},
		"koreksi harga baris":  {"POST", "/api/v1/purchases/" + purchase + "/corrections", J{"reason": "x", "settlement": "EXTERNAL", "items": []J{{"purchase_item_id": v.purchaseItem, "new_cost_rp": "1", "expected_cost_rp": "300000"}}}},
		"koreksi lewat laci":   {"POST", "/api/v1/purchases/" + purchase + "/corrections", J{"reason": "x", "settlement": "REGISTER", "cashier_session_id": v.shop.Shift, "items": []J{{"purchase_item_id": bought.Str("data", "items", 0, "id"), "new_cost_rp": "1", "expected_cost_rp": "150000"}}}},
	} {
		r := own.Do(c.method, c.path, c.body, "If-Match", "1", "Idempotency-Key", testkit.Key())
		if r.Status < 400 || r.Status >= 500 {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	for name, r := range map[string]testkit.Response{
		"quote shift lain":  attacker.Cashier.Do("POST", "/api/v1/sales/quote", J{"cashier_session_id": v.shop.Shift, "items": []J{{"product_unit_id": mine.PU[0], "quantity": "1"}}}),
		"quote barang lain": attacker.Quote(testkit.Line{Unit: v.coffee.PU[0], Qty: "1"}),
		"jual shift lain": attacker.Cashier.Post("/api/v1/sales", J{"cashier_session_id": v.shop.Shift, "items": []J{{"product_unit_id": mine.PU[0], "quantity": "1", "expected_unit_price_rp": "2000", "expected_price_version": "1", "expected_inventory_version": "3"}},
			"unpack_plan": []J{}, "unpack_confirmed": false, "expected_total_rp": "2000", "expected_policy_version": "1", "eligibility_confirmed": nil, "payments": []J{{"method": "CASH", "amount_rp": "2000", "tendered_rp": "2000"}}}),
		"jual barang lain": attacker.Cashier.Post("/api/v1/sales", J{"cashier_session_id": attacker.Shift, "items": []J{{"product_unit_id": v.coffee.PU[0], "quantity": "1", "expected_unit_price_rp": "7771", "expected_price_version": "1", "expected_inventory_version": "3"}},
			"unpack_plan": []J{}, "unpack_confirmed": false, "expected_total_rp": "7771", "expected_policy_version": "1", "eligibility_confirmed": nil, "payments": []J{{"method": "CASH", "amount_rp": "7771", "tendered_rp": "7771"}}}),
	} {
		if r.Status < 400 || r.Status >= 500 {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	if after := fingerprint(t, v.app); after != before {
		t.Errorf("data usaha lain berubah:\n%s\n---\n%s", before, after)
	}
}
