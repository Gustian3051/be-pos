package integration

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/pos/backend/internal/config"
)

func (e *env) raw(method, path string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

func TestR01RefreshReuseRevokesTheFamily(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	login := e.login(s.username, "refresh-dev")
	first := login.Data["refresh_token"].(string)
	second := e.must("POST", "/auth/refresh", "", map[string]any{"refresh_token": first}).Data["refresh_token"].(string)
	// Di luar masa tenggang, pemakaian ulang dianggap kebocoran.
	e.exec(`UPDATE refresh_tokens SET rotated_at=rotated_at-interval '1 minute' WHERE rotated_at IS NOT NULL`)
	status(t, e.do("POST", "/auth/refresh", "", map[string]any{"refresh_token": first}), http.StatusUnauthorized, "token lama dipakai ulang")
	status(t, e.do("POST", "/auth/refresh", "", map[string]any{"refresh_token": second}), http.StatusUnauthorized, "turunan ikut dicabut")
}

func TestR02R03HeadersAndSwagger(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.TrustedOrigins = []string{"http://app.test"} })
	preflight := e.raw("OPTIONS", "/api/v1/me", "Origin", "http://app.test", "Accept-Encoding", "gzip")
	equal(t, preflight.Header().Get("Content-Encoding"), "", "204 tanpa Content-Encoding")
	equal(t, preflight.Body.Len(), 0, "204 tanpa isi")
	get := e.raw("GET", "/health/live", "Origin", "http://app.test", "Accept-Encoding", "gzip")
	vary := strings.Join(get.Header().Values("Vary"), ",")
	if !strings.Contains(vary, "Origin") || !strings.Contains(vary, "Accept-Encoding") {
		t.Errorf("Vary = %q", vary)
	}
	equal(t, get.Header().Get("Content-Encoding"), "gzip", "isi tetap dikompresi")

	page := e.raw("GET", "/swagger/index.html")
	if !strings.Contains(page.Header().Get("Content-Security-Policy"), "script-src 'self' 'unsafe-inline'") {
		t.Errorf("CSP swagger: %q", page.Header().Get("Content-Security-Policy"))
	}
	production := newEnv(t, func(c *config.Config) { c.Environment = "production" })
	equal(t, production.raw("GET", "/swagger/index.html").Code, http.StatusNotFound, "swagger mati di produksi")
}

func TestR05R06R07AccountAndDeviceAdministration(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	username := s.user("cashier")
	id := e.text(`SELECT id::text FROM users WHERE username=$1`, username)
	version := e.count(`SELECT version FROM users WHERE id=$1`, id)
	token := e.token(username, "kasir-r5")
	equal(t, e.count(`SELECT version FROM users WHERE id=$1`, id), version, "login tidak menaikkan version")

	e.must("POST", "/admin/users/"+id+"/reset-password", s.owner, map[string]any{"password": password})
	status(t, e.do("GET", "/me", token, nil), http.StatusUnauthorized, "token lama setelah reset")
	status(t, e.do("GET", "/me", e.token(username, "kasir-r5"), nil), http.StatusOK, "login baru")

	e.exec(`UPDATE users SET status='inactive',failed_login_count=5,locked_until=now()+interval '1 hour' WHERE id=$1`, id)
	role := e.text(`SELECT role_id::text FROM users WHERE id=$1`, id)
	e.must("PUT", "/admin/users/"+id, s.owner, map[string]any{"role_id": role, "full_name": "Aktif Lagi", "status": "active", "version": s.version("users", id)})
	status(t, e.login(username, "kasir-r5"), http.StatusOK, "aktif tanpa sisa kunci")
	equal(t, e.count(`SELECT count(*) FROM audit_logs WHERE store_id=$1 AND action='user.update' AND before_data->>'status'='inactive'`, s.id), 1, "audit nilai lama")

	owner := e.text(`SELECT id::text FROM users WHERE username=$1`, s.username)
	ownerRole := e.text(`SELECT role_id::text FROM users WHERE id=$1`, owner)
	r := e.do("PUT", "/admin/users/"+strings.ToUpper(owner), s.owner, map[string]any{"role_id": ownerRole, "full_name": "Pemilik", "status": "inactive", "version": s.version("users", owner)})
	equal(t, r.Code, "cannot_disable_self", "UUID huruf besar")

	device := e.text(`SELECT id::text FROM devices WHERE store_id=$1 AND code='kasir-r5'`, s.id)
	e.must("POST", "/admin/devices/"+device+"/revoke", s.owner, nil)
	e.must("POST", "/admin/devices/"+device+"/restore", s.owner, nil)
	status(t, e.login(username, "kasir-r5"), http.StatusOK, "perangkat dipulihkan")
	other := e.newStore()
	status(t, e.do("POST", "/admin/devices/"+device+"/restore", other.owner, nil), http.StatusNotFound, "toko lain")
}

func TestR08R09CustomerAuditAndStatus(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	id := s.must("POST", "/customers", s.owner, map[string]any{"code": "C" + short(), "name": "Nama Lama", "status": "inactive"}).Data["id"].(string)
	equal(t, e.text(`SELECT status FROM customers WHERE id=$1`, id), "inactive", "status saat dibuat")
	p := s.product(1000)
	s.stock(p, 5)
	rejected(t, e.do("POST", "/sales", s.owner, s.saleBody(p, 1, 1000, "debt", map[string]any{"customer_id": id})), "utang pelanggan nonaktif")
	code := e.text(`SELECT code FROM customers WHERE id=$1`, id)
	e.must("PUT", "/customers/"+id, s.owner, map[string]any{"code": code, "name": "Nama Baru", "version": s.version("customers", id)})
	equal(t, e.text(`SELECT before_data->>'name' FROM audit_logs WHERE store_id=$1 AND action='customer.update'`, s.id), "Nama Lama", "audit nilai lama")
}

func TestR10R11ErrorsAreNotInternal(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	for _, path := range []string{"/sales/bukan-uuid", "/products/bukan-uuid", "/purchases/bukan-uuid"} {
		rejected(t, e.do("GET", path, s.owner, nil), path)
	}
	rejected(t, e.do("POST", "/customers", s.owner, map[string]any{"code": "C" + short(), "name": "A", "phone": strings.Repeat("9", 80)}), "telepon terlalu panjang")
	category := e.must("POST", "/categories", s.owner, map[string]any{"name": "Kat " + short()}).Data["id"].(string)
	stale := map[string]any{"name": "Baru " + short(), "status": "active", "version": 999}
	status(t, e.do("PUT", "/categories/"+category, s.owner, stale), http.StatusConflict, "versi kategori usang")
	status(t, e.do("PUT", "/products/"+p.id, s.owner, map[string]any{"version": 999}), http.StatusConflict, "versi produk usang")
	status(t, e.do("PUT", "/products/"+uuid.NewString(), s.owner, map[string]any{"version": 1}), http.StatusNotFound, "produk tidak ada")
	s.openShift(s.owner)
	r := e.do("POST", "/shifts", s.owner, map[string]any{"opening_amount": 1})
	equal(t, r.Code, "shift_already_open", "kode sif ganda")
	status(t, e.do("GET", "/sales?page=9000000000000000000", s.owner, nil), http.StatusOK, "halaman sangat besar")
	status(t, e.do("GET", "/sales?from=kemarin", s.owner, nil), http.StatusUnprocessableEntity, "tanggal salah")
	status(t, e.do("GET", "/admin/audit-logs?to=salah", s.owner, nil), http.StatusUnprocessableEntity, "tanggal audit salah")
}

func TestR13DiscountAndTinyQuantity(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	e.exec(`UPDATE stores SET discount_approval_threshold_bps=1000 WHERE id=$1`, s.id)
	p := s.product(100000)
	s.stock(p, 10)
	cashier := e.token(s.user("cashier"), "kasir-r13")
	r := e.do("POST", "/sales", cashier, s.saleBody(p, 1, 89991, "qris", map[string]any{"transaction_discount": 10009}))
	equal(t, r.Code, "approval_required", "diskon 10,009%")
	status(t, e.do("POST", "/sales", cashier, s.saleBody(p, 1, 90000, "qris", map[string]any{"transaction_discount": 10000})), http.StatusCreated, "tepat 10%")
	e.exec(`UPDATE units SET allows_fraction=true WHERE id=$1`, s.unit)
	cheap := s.product(100)
	s.stock(cheap, 10)
	body := s.saleBody(cheap, 1, 100, "qris", map[string]any{
		"items":    []any{map[string]any{"product_unit_id": cheap.unit, "quantity_milli": 1000}, map[string]any{"product_unit_id": cheap.unit, "quantity_milli": 1}},
		"payments": []any{map[string]any{"method": "qris", "amount": 100}},
	})
	rejected(t, e.do("POST", "/sales", s.owner, body), "baris bernilai nol")
}

func TestR14CostDataHiddenFromCashier(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(5000)
	s.buy(p, 10, 3000, nil)
	e.exec(`UPDATE product_units SET purchase_price=3000 WHERE id=$1`, p.unit)
	cashier := e.token(s.user("cashier"), "kasir-r14")
	supervisor := e.token(s.user("supervisor"), "spv-r14")
	body := s.saleBody(p, 1, 5000, "qris", nil)
	created := e.do("POST", "/sales", cashier, body)
	status(t, created, http.StatusCreated, "jual")
	id := body["id"].(string)
	saleCost := func(token, path string) int64 {
		r := e.must("GET", path, token, nil)
		root := r.Data
		if transaction, ok := root["transaction"].(map[string]any); ok {
			root = transaction
		}
		return num(root["sale"].(map[string]any)["cost_total"])
	}
	equal(t, saleCost(cashier, "/sales/"+id), 0, "kasir detail")
	equal(t, saleCost(cashier, "/sales/"+id+"/receipt"), 0, "kasir struk")
	equal(t, num(created.Data["sale"].(map[string]any)["cost_total"]), 0, "kasir respons jual")
	equal(t, saleCost(s.owner, "/sales/"+id), 3000, "owner")
	equal(t, saleCost(supervisor, "/sales/"+id), 3000, "supervisor")
	if list := string(e.must("GET", "/sales", cashier, nil).Body); !strings.Contains(list, `"cost_total":0`) || strings.Contains(list, `"cost_total":3000`) {
		t.Errorf("daftar penjualan memuat HPP: %s", list)
	}
	detail := e.must("GET", "/products/"+p.id, cashier, nil)
	equal(t, num(detail.Data["product"].(map[string]any)["hpp_per_base_milli"]), 0, "HPP produk")
	equal(t, num(detail.Data["units"].([]any)[0].(map[string]any)["purchase_price"]), 0, "harga beli")
	owner := e.must("GET", "/products/"+p.id, s.owner, nil)
	equal(t, num(owner.Data["units"].([]any)[0].(map[string]any)["purchase_price"]), 3000, "harga beli owner")
	status(t, e.do("GET", "/inventory/products/"+p.id+"/card", cashier, nil), http.StatusForbidden, "mutasi stok")
	status(t, e.do("GET", "/inventory/products/"+p.id+"/card", s.owner, nil), http.StatusOK, "mutasi stok owner")
	status(t, e.do("GET", "/inventory/balances", cashier, nil), http.StatusOK, "saldo tetap terlihat")
}

func TestR15VoidReturnsMenuIngredients(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	ingredient := s.product(0, map[string]any{"product_kind": "ingredient"})
	s.stock(ingredient, 100)
	menu := s.product(5000, map[string]any{"product_kind": "menu", "recipe": map[string]any{"yield_quantity_milli": 1000, "items": []any{map[string]any{"ingredient_product_id": ingredient.id, "quantity_milli": 2000}}}})
	voided := s.sell(menu, 3, 15000, "qris", nil)
	equal(t, s.balance(ingredient), 94000, "bahan terpakai")
	status(t, s.void(voided.id), http.StatusCreated, "void")
	equal(t, s.balance(ingredient), 100000, "bahan kembali")
	returned := s.sell(menu, 1, 5000, "qris", nil)
	status(t, s.returnSale(returned, 1000, "qris", nil), http.StatusCreated, "retur")
	equal(t, s.balance(ingredient), 98000, "retur tidak mengembalikan bahan")
}

func TestR16PurchaseDetails(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	a, b, c := s.product(1000), s.product(1000), s.product(1000)
	line := func(p product, discount int64) map[string]any {
		return map[string]any{"product_unit_id": p.unit, "quantity_milli": 1000, "unit_cost": 100, "discount": discount}
	}
	// Barang gratis (diskon penuh) bersama ongkir.
	for _, items := range [][]any{{line(a, 100)}, {line(a, 0), line(b, 100), line(c, 100)}} {
		id := e.must("POST", "/purchases", s.owner, map[string]any{"supplier_id": s.supplier(), "items": items, "additional_cost": 500}).Data["id"].(string)
		var receive []any
		for _, p := range []product{a, b, c} {
			if e.count(`SELECT count(*) FROM purchase_items WHERE purchase_id=$1 AND product_id=$2`, id, p.id) == 1 {
				receive = append(receive, map[string]any{"purchase_item_id": e.text(`SELECT id::text FROM purchase_items WHERE purchase_id=$1 AND product_id=$2`, id, p.id), "quantity_milli": 1000})
			}
		}
		status(t, e.do("POST", "/purchases/"+id+"/receive", s.owner, map[string]any{"items": receive}), http.StatusOK, "terima barang gratis")
	}

	e.exec(`UPDATE units SET allows_fraction=true WHERE id=$1`, s.unit)
	order := s.order(a, 3, 100, map[string]any{"purchased_at": time.Now().Add(-48 * time.Hour), "paid_amount": 100, "payment_method": "transfer"})
	equal(t, e.count(`SELECT count(*) FROM payments WHERE purchase_id=$1 AND paid_at>now()-interval '1 hour'`, order.id), 1, "paid_at memakai waktu server")
	due := "2027-01-15T00:00:00Z"
	part := func(qty int64) map[string]any {
		return map[string]any{"items": []any{map[string]any{"purchase_item_id": order.item, "quantity_milli": qty}}, "due_date": due}
	}
	for _, qty := range []int64{1000, 1000, 1000} {
		e.must("POST", "/purchases/"+order.id+"/receive", s.owner, part(qty))
	}
	equal(t, e.count(`SELECT sum(cost_total)::bigint FROM purchase_receipt_items WHERE purchase_item_id=$1`, order.item), 300, "biaya penerimaan pas")
	equal(t, e.text(`SELECT due_date::text FROM payables WHERE purchase_id=$1`, order.id), "2027-01-15", "jatuh tempo")
	status(t, s.returnPurchase(order, 1000, "payable", nil), http.StatusCreated, "retur sebagian")
	equal(t, e.text(`SELECT status FROM purchases WHERE id=$1`, order.id), "received", "belum retur penuh")
	status(t, s.returnPurchase(order, 2000, "transfer", nil), http.StatusCreated, "retur sisanya")
	equal(t, e.text(`SELECT status FROM purchases WHERE id=$1`, order.id), "returned", "retur penuh")
}

func TestR17InventoryRules(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	s.stock(p, 10)
	adjust := func(p product, qty int64, extra map[string]any) response {
		body := map[string]any{"id": uuid.NewString(), "product_id": p.id, "movement_type": "adjustment", "quantity_milli": qty, "reason": "uji"}
		for k, v := range extra {
			body[k] = v
		}
		return e.do("POST", "/inventory/adjustments", s.owner, body)
	}
	rejected(t, adjust(p, 1000, map[string]any{"occurred_at": time.Now().Add(48 * time.Hour)}), "masa depan")
	rejected(t, adjust(p, 1000, map[string]any{"occurred_at": time.Now().AddDate(0, -3, 0)}), "terlalu lampau")
	rejected(t, adjust(p, 500, nil), "pecahan pada satuan utuh")
	rejected(t, e.do("POST", "/inventory/opnames", s.owner, map[string]any{"items": []any{map[string]any{"product_id": p.id, "physical_quantity_milli": 1500}}}), "opname pecahan")
	rejected(t, e.do("POST", "/purchases", s.owner, map[string]any{"supplier_id": s.supplier(), "items": []any{map[string]any{"product_unit_id": p.unit, "quantity_milli": 1500, "unit_cost": 100}}}), "beli pecahan")

	batched := s.product(1000, map[string]any{"track_batch": true})
	early := time.Now().AddDate(0, 1, 0)
	s.addBatch(batched, 1, "SAMA", early)
	s.addBatch(batched, 1, "SAMA", early.AddDate(1, 0, 0))
	equal(t, e.text(`SELECT expires_on::text FROM stock_batches WHERE product_id=$1`, batched.id), early.Format("2006-01-02"), "tanggal paling awal dipertahankan")
}

func TestR18HistoricalMovementValueIsStable(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(5000)
	s.buy(p, 10, 1000, nil)
	e.must("POST", "/inventory/adjustments", s.owner, map[string]any{"id": uuid.NewString(), "product_id": p.id, "movement_type": "damage", "quantity_milli": -2000, "reason": "rusak"})
	cost := func() int64 {
		return num(e.must("GET", "/reports/sales-summary", s.owner, nil).Data["stock_out_non_sales_cost"])
	}
	before := cost()
	e.exec(`UPDATE product_costs SET average_cost_per_base_milli=9000 WHERE product_id=$1`, p.id)
	equal(t, cost(), before, "nilai lampau tidak berubah")
	equal(t, before, 2000, "2 unit x 1000")
}

func TestR19CatalogDetails(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	box := e.must("POST", "/products/"+p.id+"/units", s.owner, map[string]any{"unit_id": s.box, "conversion_factor_milli": 12000, "sale_price": 11000, "is_default_sale": true}).Data["id"].(string)
	equal(t, e.count(`SELECT count(*) FROM product_units WHERE product_id=$1 AND is_default_sale`, p.id), 1, "satu satuan default")
	r := e.do("POST", "/products/"+p.id+"/units", s.owner, map[string]any{"unit_id": s.box, "conversion_factor_milli": 24000, "sale_price": 1})
	equal(t, r.Code, "product_unit_exists", "satuan ganda")

	rule := e.must("POST", "/product-units/"+box+"/price-rules", s.owner, map[string]any{"minimum_quantity_milli": 1000, "price": 9000}).Data["id"].(string)
	changed := e.do("PUT", "/price-rules/"+rule, s.owner, map[string]any{"price": 9500})
	status(t, changed, http.StatusOK, "ubah aturan harga")
	rule = changed.Data["id"].(string)
	equal(t, e.count(`SELECT price FROM price_rules WHERE id=$1 AND minimum_quantity_milli=1000`, rule), 9500, "harga")
	other := e.newStore()
	status(t, e.do("DELETE", "/price-rules/"+rule, other.owner, nil), http.StatusNotFound, "toko lain")
	status(t, e.do("DELETE", "/price-rules/"+rule, s.owner, nil), http.StatusNoContent, "hapus aturan")

	ingredient := s.product(0, map[string]any{"product_kind": "ingredient"})
	menu := s.product(5000, map[string]any{"product_kind": "menu", "recipe": map[string]any{"yield_quantity_milli": 1000, "items": []any{map[string]any{"ingredient_product_id": ingredient.id, "quantity_milli": 1000}}}})
	recipe := map[string]any{"yield_quantity_milli": 1000, "items": []any{map[string]any{"ingredient_product_id": ingredient.id, "quantity_milli": 2000}}}
	version := num(e.must("GET", "/products/"+menu.id+"/recipe", s.owner, nil).Data["version"])
	recipe["version"] = version
	status(t, e.do("PUT", "/products/"+menu.id+"/recipe", s.owner, recipe), http.StatusOK, "simpan resep")
	status(t, e.do("PUT", "/products/"+menu.id+"/recipe", s.owner, recipe), http.StatusConflict, "versi resep usang")

	e.exec(`UPDATE product_costs SET average_cost_per_base_milli=4321 WHERE product_id=$1`, p.id)
	updated := e.must("PUT", "/products/"+p.id, s.owner, map[string]any{"name": "Nama", "version": s.version("products", p.id)})
	equal(t, num(updated.Data["hpp_per_base_milli"]), 4321, "HPP pada respons update")
}

func TestR20EmployeeWithoutAccountStaysEditable(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	id, _ := s.employee("cashier", nil)
	e.exec(`UPDATE employees SET user_id=NULL WHERE id=$1`, id)
	status(t, e.do("PUT", "/employees/"+id, s.owner, map[string]any{"position": "Gudang", "version": s.version("employees", id)}), http.StatusOK, "ubah tanpa akun")
}

func TestR21SchemaHasNoRedundantIndexes(t *testing.T) {
	e := newEnv(t)
	equal(t, e.count(`SELECT count(*) FROM pg_indexes WHERE indexname IN ('sync_operations_device_sequence_idx','stock_movements_product_created_desc_idx')`), 0, "index berlebih")
}
