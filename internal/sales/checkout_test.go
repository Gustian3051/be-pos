package sales_test

import (
	"sync"
	"testing"

	"github.com/pos/backend/internal/cashier"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/purchasing"
	"github.com/pos/backend/internal/sales"
	"github.com/pos/backend/internal/testkit"
)

func reconciled(t *testing.T, a *testkit.App) {
	t.Helper()
	var checks []inventory.Check
	checks = append(append(append(checks, purchasing.Checks...), cashier.Checks...), sales.Checks...)
	got, err := inventory.Reconcile(a.Ctx(), a.Pool, checks...)
	if err != nil || len(got) != 0 {
		t.Fatalf("rekonsiliasi: %v %v", got, err)
	}
}

func count(t *testing.T, a *testkit.App, query string) int {
	t.Helper()
	var n int
	if err := a.Owner.QueryRow(t.Context(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func both(a, b func() testkit.Response) (testkit.Response, testkit.Response) {
	var wg sync.WaitGroup
	var x, y testkit.Response
	wg.Add(2)
	go func() { defer wg.Done(); x = a() }()
	go func() { defer wg.Done(); y = b() }()
	wg.Wait()
	return x, y
}

// AT-05 dan fixture database bagian 9.
func TestMixedUnitCheckout(t *testing.T) {
	shop, coffee := stocked(t)
	r := shop.Sell(mixedCart(coffee)...)
	if r.Status != 201 || r.Str("data", "number") != "SL-000001" || r.Str("data", "status") != "POSTED" || r.Str("data", "total_rp") != "207000" ||
		r.Str("data", "receipt_path") != "/api/v1/sales/"+r.Str("data", "id")+"/receipt" ||
		r.Str("data", "affected_inventory_versions", 0, "version") != "3" || contains(r.Body, "cogs") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	inv := shop.Owner.Do("GET", "/api/v1/inventory/"+coffee.ID, nil)
	if inv.Str("data", "base_qty") != "377" || inv.Str("data", "value_rp") != "565500" ||
		inv.Str("data", "buckets", 0, "quantity") != "3" || inv.Str("data", "buckets", 1, "quantity") != "7" || inv.Str("data", "buckets", 2, "quantity") != "7" {
		t.Fatalf("stok: %s", inv.Body)
	}
	if got := count(t, shop.App, `SELECT cogs_rp::int FROM sales`); got != 184500 {
		t.Fatalf("HPP %d", got)
	}
	if got := count(t, shop.App, `SELECT (total_rp-cogs_rp)::int FROM sales`); got != 22500 {
		t.Fatalf("laba %d", got)
	}
	if got := shop.Cashier.Do("GET", "/api/v1/cashier/sessions/current", nil); got.Str("data", "expected_cash_rp") != "407000" {
		t.Fatalf("kas: %s", got.Body)
	}
	for _, sql := range []string{`UPDATE sales SET total_rp=1`, `DELETE FROM sale_items`, `UPDATE sale_payments SET amount_rp=1`} {
		if _, err := shop.App.Pool.Exec(shop.App.Ctx(), sql); err == nil {
			t.Errorf("%s harus ditolak", sql)
		}
	}
	reconciled(t, shop.App)
}

// AT-07: penjualan curah dan sisa nilai habis.
func TestPoolSale(t *testing.T) {
	shop := testkit.NewShop(testkit.NewApp(t))
	rice := shop.Owner.Rice()
	shop.Owner.Opening(rice.ID, rice.PU[0], "3000", "37000")
	r := shop.Sell(line(rice.PU[1], "0.25"))
	if r.Status != 201 || r.Str("data", "total_rp") != "3750" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	inv := shop.Owner.Do("GET", "/api/v1/inventory/"+rice.ID, nil)
	if inv.Str("data", "base_qty") != "2750" || inv.Str("data", "value_rp") != "33917" {
		t.Fatalf("%s", inv.Body)
	}
	if r := shop.Sell(line(rice.PU[0], "2750")); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	inv = shop.Owner.Do("GET", "/api/v1/inventory/"+rice.ID, nil)
	if inv.Str("data", "base_qty") != "0" || inv.Str("data", "value_rp") != "0" {
		t.Fatalf("sisa nilai: %s", inv.Body)
	}
	reconciled(t, shop.App)
}

// AT-08: dua kasir berebut stok terakhir.
func TestLastUnitSoldOnce(t *testing.T) {
	shop := testkit.NewShop(testkit.NewApp(t))
	coffee := shop.Owner.Coffee()
	shop.Owner.Opening(coffee.ID, coffee.PU[2], "1", "150000")
	second := testkit.NewShop(shop.App)
	first := shop.CheckoutBody(shop.Quote(line(coffee.PU[2], "1")))
	other := second.CheckoutBody(second.Quote(line(coffee.PU[2], "1")))
	x, y := both(func() testkit.Response { return shop.Cashier.Post("/api/v1/sales", first) },
		func() testkit.Response { return second.Cashier.Post("/api/v1/sales", other) })
	if x.Status+y.Status != 201+409 {
		t.Fatalf("%d %s | %d %s", x.Status, x.Body, y.Status, y.Body)
	}
	if count(t, shop.App, `SELECT count(*) FROM sales`) != 1 || count(t, shop.App, `SELECT base_qty::int FROM inventories`) != 0 {
		t.Fatal("oversell")
	}
	reconciled(t, shop.App)
}

// AT-09: kegagalan setelah stok dan pembayaran ditulis membatalkan semuanya.
func TestFailureBeforeCommitRollsBackEverything(t *testing.T) {
	shop, coffee := stocked(t)
	if _, err := shop.App.Owner.Exec(t.Context(), `
		CREATE FUNCTION fail_sale() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN IF NEW.action = 'sale.post' THEN RAISE EXCEPTION 'disuntik'; END IF; RETURN NEW; END $$;
		CREATE TRIGGER fail_sale BEFORE INSERT ON audit_logs FOR EACH ROW EXECUTE FUNCTION fail_sale()`); err != nil {
		t.Fatal(err)
	}
	body := shop.CheckoutBody(shop.Quote(mixedCart(coffee)...))
	r := shop.Cashier.Do("POST", "/api/v1/sales", body, "Idempotency-Key", "key-gagal-00000001")
	if r.Status != 500 || contains(r.Body, "disuntik") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	for name, query := range map[string]string{
		"sales":     `SELECT count(*) FROM sales`,
		"payments":  `SELECT count(*) FROM sale_payments`,
		"movements": `SELECT count(*) FROM stock_movements WHERE source_type='SALE'`,
		"kas":       `SELECT count(*) FROM cash_movements`,
		"key":       `SELECT count(*) FROM idempotency_keys WHERE operation='sale.post'`,
	} {
		if n := count(t, shop.App, query); n != 0 {
			t.Errorf("%s tersisa %d", name, n)
		}
	}
	inv := shop.Owner.Do("GET", "/api/v1/inventory/"+coffee.ID, nil)
	if inv.Str("data", "version") != "2" || inv.Str("data", "buckets", 0, "quantity") != "5" {
		t.Fatalf("stok berubah: %s", inv.Body)
	}
	// Key yang sama bisa dipakai lagi setelah gangguan hilang.
	if _, err := shop.App.Owner.Exec(t.Context(), `DROP TRIGGER fail_sale ON audit_logs`); err != nil {
		t.Fatal(err)
	}
	if r := shop.Cashier.Do("POST", "/api/v1/sales", body, "Idempotency-Key", "key-gagal-00000001"); r.Status != 201 {
		t.Fatalf("retry: %d %s", r.Status, r.Body)
	}
}

// AT-10 dan AT-30: retry dan kembaran bersamaan menghasilkan satu penjualan.
func TestIdempotentCheckout(t *testing.T) {
	shop, coffee := stocked(t)
	body := shop.CheckoutBody(shop.Quote(line(coffee.PU[2], "1")))
	post := func() testkit.Response {
		return shop.Cashier.Do("POST", "/api/v1/sales", body, "Idempotency-Key", "key-kembar-0000001")
	}
	x, y := both(post, post)
	z := post() // respons hilang lalu diulang
	if x.Status != 201 || y.Status != 201 || x.Body != y.Body || z.Body != x.Body {
		t.Fatalf("%d %s | %d %s | %s", x.Status, x.Body, y.Status, y.Body, z.Body)
	}
	body["eligibility_confirmed"] = true
	code(t, post(), 409, "IDEMPOTENCY_CONFLICT")
	if n := count(t, shop.App, `SELECT count(*) FROM sales`); n != 1 {
		t.Fatalf("sales %d", n)
	}
}

// AT-11
func TestPayments(t *testing.T) {
	shop, coffee := stocked(t)
	body := shop.CheckoutBody(shop.Quote(mixedCart(coffee)...))
	body["payments"] = []JSON{{"method": "CASH", "amount_rp": "207000", "tendered_rp": "200000"}}
	code(t, shop.Cashier.Post("/api/v1/sales", body), 422, "PAYMENT_MISMATCH")
	body["payments"] = []JSON{{"method": "CASH", "amount_rp": "200000", "tendered_rp": "200000"}}
	code(t, shop.Cashier.Post("/api/v1/sales", body), 422, "PAYMENT_MISMATCH")
	body["payments"] = []JSON{{"method": "CASH", "amount_rp": "207000", "tendered_rp": "210000", "change_rp": "9000"}}
	code(t, shop.Cashier.Post("/api/v1/sales", body), 400, "INVALID_JSON")
	body["payments"] = []JSON{{"method": "CASH", "amount_rp": "207000", "tendered_rp": "210000"}}
	r := shop.Cashier.Post("/api/v1/sales", body)
	if r.Status != 201 || r.Str("data", "payments", 0, "change_rp") != "3000" || r.Str("data", "payments", 0, "verification") != "MANUAL" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	mixed := shop.CheckoutBody(shop.Quote(line(coffee.PU[2], "1")))
	mixed["payments"] = []JSON{{"method": "CASH", "amount_rp": "65000", "tendered_rp": "65000"},
		{"method": "QRIS", "amount_rp": "100000", "external_reference": "qr-1"}}
	if r := shop.Cashier.Post("/api/v1/sales", mixed); r.Status != 201 {
		t.Fatalf("campuran: %d %s", r.Status, r.Body)
	}
	// Hanya tunai yang masuk laci: 200000 + 207000 + 65000.
	if got := shop.Cashier.Do("GET", "/api/v1/cashier/sessions/current", nil); got.Str("data", "expected_cash_rp") != "472000" {
		t.Fatalf("kas: %s", got.Body)
	}
	reconciled(t, shop.App)
}

// AT-03, AT-20, AT-25 dan konfirmasi unpack.
func TestStaleQuoteIsRejected(t *testing.T) {
	shop, coffee := stocked(t)
	body := shop.CheckoutBody(shop.Quote(line(coffee.PU[0], "3")))

	body["unpack_confirmed"] = false
	code(t, shop.Cashier.Post("/api/v1/sales", body), 422, "INVALID_UNPACK_PLAN")
	body["unpack_confirmed"] = true
	plan := body["unpack_plan"]
	body["unpack_plan"] = []JSON{}
	code(t, shop.Cashier.Post("/api/v1/sales", body), 422, "INVALID_UNPACK_PLAN")
	body["unpack_plan"] = plan
	body["expected_total_rp"] = "1"
	body["payments"] = []JSON{{"method": "CASH", "amount_rp": "1", "tendered_rp": "1"}}
	code(t, shop.Cashier.Post("/api/v1/sales", body), 409, "PRICE_CHANGED")

	// Stok berubah oleh penjualan lain: rencana lama tidak diganti diam-diam.
	old := shop.CheckoutBody(shop.Quote(line(coffee.PU[0], "3")))
	if r := shop.Sell(line(coffee.PU[2], "1")); r.Status != 201 {
		t.Fatalf("%s", r.Body)
	}
	code(t, shop.Cashier.Post("/api/v1/sales", old), 409, "INVENTORY_CHANGED")

	// Harga berubah setelah quote.
	old = shop.CheckoutBody(shop.Quote(line(coffee.PU[2], "1")))
	shop.Owner.Do("PATCH", "/api/v1/products/"+coffee.ID+"/units/"+coffee.PU[2]+"/price",
		JSON{"selling_price_rp": "170000", "reason": "naik"}, "If-Match", "1")
	code(t, shop.Cashier.Post("/api/v1/sales", old), 409, "PRICE_CHANGED")

	// Kemasan terlanjur dibuka: catat unpack mandiri, lalu quote ulang.
	version := shop.Owner.InventoryVersion(coffee.ID)
	if r := shop.Cashier.Post("/api/v1/inventory/unpacks", JSON{"reason": "sudah dibuka", "confirmed": true, "steps": []JSON{
		{"parent_product_unit_id": coffee.PU[2], "parent_quantity": "1", "child_product_unit_id": coffee.PU[1], "expected_inventory_version": version}}}); r.Status != 201 {
		t.Fatalf("unpack: %s", r.Body)
	}
	if q := shop.Quote(line(coffee.PU[1], "2")); q.Status != 200 || q.Len("data", "unpack_plan") != 0 {
		t.Fatalf("quote ulang: %s", q.Body)
	}
	reconciled(t, shop.App)
}

// AT-12 dan AT-26
func TestRestrictedAndPolicyChanges(t *testing.T) {
	shop := testkit.NewShop(testkit.NewApp(t))
	p := restrictedProduct(shop)
	setEligible(shop, true)
	body := shop.CheckoutBody(shop.Quote(line(p.PU[0], "1")))
	for _, confirmed := range []any{nil, false} {
		body["eligibility_confirmed"] = confirmed
		code(t, shop.Cashier.Post("/api/v1/sales", body), 422, "RESTRICTED_SALE")
	}
	body["eligibility_confirmed"] = true
	setEligible(shop, false) // aturan berubah setelah quote
	code(t, shop.Cashier.Post("/api/v1/sales", body), 422, "RESTRICTED_SALE")
	setEligible(shop, true) // layak lagi, tetapi versi kebijakan sudah beda
	code(t, shop.Cashier.Post("/api/v1/sales", body), 409, "POLICY_CHANGED")
	body = shop.CheckoutBody(shop.Quote(line(p.PU[0], "1")))
	body["eligibility_confirmed"] = true
	if r := shop.Cashier.Post("/api/v1/sales", body); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if n := count(t, shop.App, `SELECT count(*) FROM sales WHERE eligibility_confirmed`); n != 1 {
		t.Fatalf("konfirmasi tidak tersimpan: %d", n)
	}
}

// AT-26: pencabutan kelayakan tepat saat checkout. Penjualan hanya sah bila
// selesai sebelum aturan baru berlaku.
func TestPolicyChangeDuringCheckout(t *testing.T) {
	shop := testkit.NewShop(testkit.NewApp(t))
	p := restrictedProduct(shop)
	for i := range 8 {
		setEligible(shop, true)
		body := shop.CheckoutBody(shop.Quote(line(p.PU[0], "1")))
		body["eligibility_confirmed"] = true
		version := shop.Owner.Do("GET", "/api/v1/settings/compliance", nil).Str("data", "version")
		sale, revoked := both(func() testkit.Response { return shop.Cashier.Post("/api/v1/sales", body) },
			func() testkit.Response {
				return shop.Owner.Do("PATCH", "/api/v1/settings/compliance",
					JSON{"restricted_sales_eligible": false, "reason": "dicabut"}, "If-Match", version)
			})
		if revoked.Status != 200 {
			t.Fatalf("iterasi %d: %d %s", i, revoked.Status, revoked.Body)
		}
		if sale.Status != 201 && sale.Str("error", "code") != "RESTRICTED_SALE" {
			t.Fatalf("iterasi %d: %d %s", i, sale.Status, sale.Body)
		}
	}
	if n := count(t, shop.App, `SELECT count(*) FROM sales s JOIN outlets st ON st.business_id=s.business_id
		WHERE s.policy_version >= st.policy_version`); n != 0 {
		t.Fatalf("penjualan memakai aturan yang belum berlaku: %d", n)
	}
	reconciled(t, shop.App)
}

// AT-14: tutup shift dan checkout bersamaan berurutan, tidak pernah tumpang.
func TestCloseVersusCheckout(t *testing.T) {
	shop := testkit.NewShop(testkit.NewApp(t))
	coffee := shop.Owner.Coffee()
	shop.Owner.Opening(coffee.ID, coffee.PU[0], "100", "100000")
	register := shop.Owner.Register()
	for i := range 10 {
		kasir := shop
		kasir.Cashier = shop.App.As("CASHIER")
		kasir.Shift = kasir.Cashier.OpenShift(register, "0")
		body := kasir.CheckoutBody(kasir.Quote(line(coffee.PU[0], "1")))
		sale, closed := both(func() testkit.Response { return kasir.Cashier.Post("/api/v1/sales", body) },
			func() testkit.Response { return kasir.Cashier.CloseShift(kasir.Shift, "0", "uji") })
		want := "0"
		switch {
		case sale.Status == 201:
			want = "2000"
		case sale.Status != 409 || sale.Str("error", "code") != "SHIFT_CLOSED":
			t.Fatalf("iterasi %d: %d %s", i, sale.Status, sale.Body)
		}
		if closed.Status != 200 || closed.Str("data", "expected_cash_rp") != want {
			t.Fatalf("iterasi %d: penjualan %d tetapi tutup %s", i, sale.Status, closed.Body)
		}
	}
	reconciled(t, shop.App)
}

// TestCheckoutRecipeNoRecipe: produk RECIPE tanpa resep bisa dijual (COGS=0, stok bahan tidak berubah).
func TestCheckoutRecipeNoRecipe(t *testing.T) {
	shop := testkit.NewShop(testkit.NewApp(t))
	kopiSusu := shop.Owner.RecipeProduct()
	// Tidak ada resep terdaftar; checkout harus berhasil.
	r := shop.Sell(testkit.Line{Unit: kopiSusu.PU[0], Qty: "1"})
	if r.Status != 201 {
		t.Fatalf("want 201 got %d: %s", r.Status, r.Body)
	}
}

// TestCheckoutRecipeDeductIngredients: jual RECIPE deducts ingredients dari stok.
// Menggunakan bahan dengan factor ≠ 1 untuk memvalidasi konversi satuan yang benar.
func TestCheckoutRecipeDeductIngredients(t *testing.T) {
	shop := testkit.NewShop(testkit.NewApp(t))
	owner := shop.Owner

	// Buat produk POOL "susu" dengan dua unit: ml (factor=1) dan dl (factor=10).
	susuBody, susuUnits, susuCat := owner.ProductSpec("POOL", "GENERAL", "VOLUME", []string{"1", "10"}, []string{"10000", ""})
	susu := owner.CreateProduct(susuBody, susuUnits, susuCat)
	owner.Opening(susu.ID, susu.PU[0], "1000", "10000") // 1000 ml

	// Buat produk RECIPE "kopi susu", resep: 15 dl (factor=10) per 1 base kopi susu.
	// 15 dl = 150 ml, jadi 2 kopi susu → 30 dl = 300 ml.
	kopiSusu := owner.RecipeProduct()
	owner.PutRecipe(kopiSusu.ID, susu.PU[1], "15")

	// Jual 2 kopi susu.
	r := shop.Sell(testkit.Line{Unit: kopiSusu.PU[0], Qty: "2"})
	if r.Status != 201 {
		t.Fatalf("checkout: %d %s", r.Status, r.Body)
	}

	// Stok susu harus berkurang 2 × 15 dl = 30 dl = 300 ml (sisa 700 ml).
	stok := owner.StockOf(susu.ID)
	if stok != "700" {
		t.Fatalf("want 700 got %s", stok)
	}
}

// TestCheckoutRecipeInsufficientIngredient: checkout RECIPE ditolak bila stok bahan kurang.
func TestCheckoutRecipeInsufficientIngredient(t *testing.T) {
	shop := testkit.NewShop(testkit.NewApp(t))
	owner := shop.Owner

	// Stok susu hanya 100, resep butuh 150 per kopi susu.
	susu := owner.PoolProduct("VOLUME", "10000")
	owner.Opening(susu.ID, susu.PU[0], "100", "10000")

	kopiSusu := owner.RecipeProduct()
	owner.PutRecipe(kopiSusu.ID, susu.PU[0], "150")

	r := shop.Sell(testkit.Line{Unit: kopiSusu.PU[0], Qty: "1"})
	if r.Status != 409 || r.Str("error", "code") != "INSUFFICIENT_STOCK" {
		t.Fatalf("want 409 INSUFFICIENT_STOCK, got %d %s", r.Status, r.Body)
	}
}

// TestQuoteRecipeSkipsVersionCheck: checkout produk RECIPE tidak memeriksa inventory_version.
// Versi yang salah dari quote tidak menyebabkan penolakan.
func TestQuoteRecipeSkipsVersionCheck(t *testing.T) {
	shop := testkit.NewShop(testkit.NewApp(t))
	kopiSusu := shop.Owner.RecipeProduct()
	q := shop.Quote(testkit.Line{Unit: kopiSusu.PU[0], Qty: "1"})
	if q.Status != 200 {
		t.Fatalf("quote: %d %s", q.Status, q.Body)
	}
	body := shop.CheckoutBody(q)
	// Override inventory_version dengan nilai salah — produk RECIPE seharusnya tidak diperiksa.
	items := body["items"].([]JSON)
	items[0]["expected_inventory_version"] = "999"
	body["items"] = items
	r := shop.Cashier.Post("/api/v1/sales", body)
	if r.Status != 201 {
		t.Fatalf("checkout dengan versi salah harus berhasil untuk RECIPE: %d %s", r.Status, r.Body)
	}
}

// Pembelian dan checkout dengan urutan baris terbalik tidak boleh deadlock.
func TestPurchaseAndCheckoutDoNotDeadlock(t *testing.T) {
	shop := testkit.NewShop(testkit.NewApp(t))
	first, second := shop.Owner.Coffee(), shop.Owner.Coffee()
	shop.Owner.Opening(first.ID, first.PU[0], "1000", "1000000")
	shop.Owner.Opening(second.ID, second.PU[0], "1000", "1000000")
	supplier := shop.Owner.Supplier()
	for i := range 20 {
		body := shop.CheckoutBody(shop.Quote(line(first.PU[0], "1"), line(second.PU[0], "1")))
		purchase := JSON{"supplier_id": supplier, "payments": []JSON{{"method": "TRANSFER", "amount_rp": "2000", "external_reference": "x"}},
			"items": []JSON{
				{"product_unit_id": second.PU[0], "quantity": "1", "acquisition_cost_rp": "1000", "expected_inventory_version": shop.Owner.InventoryVersion(second.ID)},
				{"product_unit_id": first.PU[0], "quantity": "1", "acquisition_cost_rp": "1000", "expected_inventory_version": shop.Owner.InventoryVersion(first.ID)},
			}}
		sale, bought := both(func() testkit.Response { return shop.Cashier.Post("/api/v1/sales", body) },
			func() testkit.Response { return shop.Owner.Post("/api/v1/purchases", purchase) })
		for _, r := range []testkit.Response{sale, bought} {
			if r.Status != 201 && r.Status != 409 {
				t.Fatalf("iterasi %d: %d %s", i, r.Status, r.Body)
			}
		}
		if sale.Status != 201 && bought.Status != 201 {
			t.Fatalf("iterasi %d: keduanya ditolak %s | %s", i, sale.Body, bought.Body)
		}
	}
	reconciled(t, shop.App)
}
