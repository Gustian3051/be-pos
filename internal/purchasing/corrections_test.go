package purchasing_test

import (
	"strings"
	"sync"
	"testing"

	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/purchasing"
	"github.com/pos/backend/internal/testkit"
)

type buyer struct {
	t        *testing.T
	a        *testkit.App
	owner    *testkit.Client
	coffee   testkit.Product // PU[2] = dus isi 100
	supplier string
}

func newBuyer(t *testing.T) buyer {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	return buyer{t, a, owner, owner.Coffee(), owner.Supplier()}
}

// buy memposting satu pembelian dus; tiap harga menjadi satu baris berisi qty dus.
func (b buyer) buy(qty string, costs ...string) (id string, items []string) {
	b.t.Helper()
	version := b.owner.InventoryVersion(b.coffee.ID)
	var lines []JSON
	total := 0
	for _, cost := range costs {
		lines = append(lines, line(b.coffee.PU[2], qty, cost, version))
		total += atoi(cost)
	}
	r := b.owner.Post("/api/v1/purchases", JSON{"supplier_id": b.supplier, "items": lines, "payments": transfer(itoa(total))})
	if r.Status != 201 {
		b.t.Fatalf("beli: %d %s", r.Status, r.Body)
	}
	for i := range costs {
		items = append(items, r.Str("data", "items", i, "id"))
	}
	return r.Str("data", "id"), items
}

// take mengeluarkan dus lewat koreksi stok (nilai keluar rata-rata).
func (b buyer) take(qty string) {
	b.t.Helper()
	r := b.owner.Post("/api/v1/inventory/adjustments", JSON{"reason": "uji", "items": []JSON{{"product_unit_id": b.coffee.PU[2],
		"direction": "OUT", "quantity": qty, "expected_inventory_version": b.owner.InventoryVersion(b.coffee.ID)}}})
	if r.Status != 201 {
		b.t.Fatalf("keluar: %d %s", r.Status, r.Body)
	}
}

func (b buyer) stock() (qty, value string) {
	r := b.owner.Do("GET", "/api/v1/inventory/"+b.coffee.ID, nil)
	return r.Str("data", "base_qty"), r.Str("data", "value_rp")
}

func (b buyer) reconciled() {
	b.t.Helper()
	got, err := inventory.Reconcile(b.t.Context(), b.a.Pool, purchasing.Checks...)
	if err != nil || len(got) != 0 {
		b.t.Fatalf("rekonsiliasi: %v %v", got, err)
	}
}

func fix(item, newCost, expected string) JSON {
	return JSON{"purchase_item_id": item, "new_cost_rp": newCost, "expected_cost_rp": expected}
}

func correction(settlement string, shift any, items ...JSON) JSON {
	return JSON{"reason": "salah ketik", "items": items, "settlement": settlement, "cashier_session_id": shift}
}

func giveBack(item, qty string) JSON { return JSON{"purchase_item_id": item, "quantity": qty} }

func returnBody(refund string, shift any, payments []JSON, items ...JSON) JSON {
	return JSON{"reason": "barang rusak", "items": items, "expected_refund_rp": refund, "cashier_session_id": shift, "payments": payments}
}

func (b buyer) errCode(r testkit.Response, status int, code string) {
	b.t.Helper()
	if r.Status != status || r.Str("error", "code") != code {
		b.t.Fatalf("mau %d %s, dapat %d %s", status, code, r.Status, r.Body)
	}
}

func TestCostCorrection(t *testing.T) {
	b := newBuyer(t)
	shop := testkit.NewShop(b.a) // laci 200000
	shop.Owner = b.owner
	drawer := func() string {
		return shop.Cashier.Do("GET", "/api/v1/cashier/sessions/"+shop.Shift, nil).Str("data", "expected_cash_rp")
	}
	// 5 dus seharga 750000 terketik 75000, lalu 1 dus terjual.
	id, items := b.buy("5", "75000")
	sale := shop.Sell(testkit.Line{Unit: b.coffee.PU[2], Qty: "1"})
	if sale.Status != 201 || drawer() != "365000" {
		t.Fatalf("jual: %s %s", sale.Body, drawer())
	}
	path := "/api/v1/purchases/" + id + "/corrections"

	preview := b.owner.Do("POST", path+"/preview", JSON{"items": []JSON{fix(items[0], "750000", "75000")}})
	if preview.Status != 200 || preview.Str("data", "delta_rp") != "675000" || preview.Str("data", "inventory_delta_rp") != "540000" ||
		preview.Str("data", "variance_rp") != "135000" {
		t.Fatalf("pratinjau: %d %s", preview.Status, preview.Body)
	}
	b.errCode(b.owner.Post(path, correction("REGISTER", shop.Shift, fix(items[0], "750000", "75000"))), 409, "INSUFFICIENT_DRAWER_CASH")
	done := b.owner.Post(path, correction("EXTERNAL", nil, fix(items[0], "750000", "75000")))
	if done.Status != 201 || done.Str("data", "number") != "PC-000001" || done.Str("data", "delta_rp") != "675000" ||
		done.Str("data", "inventory_delta_rp") != "540000" || drawer() != "365000" {
		t.Fatalf("koreksi: %d %s", done.Status, done.Body)
	}
	if qty, value := b.stock(); qty != "400" || value != "600000" {
		t.Fatalf("stok: %s %s", qty, value)
	}
	if got := b.owner.Do("GET", "/api/v1/sales/"+sale.Str("data", "id"), nil).Str("data", "cogs_rp"); got != "15000" {
		t.Fatalf("HPP lama berubah: %s", got)
	}

	// Koreksi kedua berangkat dari harga berlaku; turun harga = uang masuk laci.
	b.errCode(b.owner.Post(path, correction("EXTERNAL", nil, fix(items[0], "700000", "75000"))), 409, "PURCHASE_CHANGED")
	if r := b.owner.Post(path, correction("REGISTER", shop.Shift, fix(items[0], "700000", "750000"))); r.Status != 201 {
		t.Fatalf("turun: %d %s", r.Status, r.Body)
	}
	if _, value := b.stock(); value != "560000" || drawer() != "415000" {
		t.Fatalf("turun: %s %s", value, drawer())
	}
	detail := b.owner.Do("GET", "/api/v1/purchases/"+id, nil)
	if detail.Str("data", "items", 0, "effective_cost_rp") != "700000" || detail.Str("data", "items", 0, "acquisition_cost_rp") != "75000" ||
		detail.Len("data", "corrections") != 2 || detail.Str("data", "total_rp") != "75000" {
		t.Fatalf("rincian: %s", detail.Body)
	}

	for name, body := range map[string]JSON{
		"selisih nol":       correction("EXTERNAL", nil, fix(items[0], "700000", "700000")),
		"dua kali":          correction("EXTERNAL", nil, fix(items[0], "1", "700000"), fix(items[0], "2", "700000")),
		"laci tanpa shift":  correction("REGISTER", nil, fix(items[0], "1", "700000")),
		"luar dengan shift": correction("EXTERNAL", shop.Shift, fix(items[0], "1", "700000")),
		"cara salah":        correction("LAIN", nil, fix(items[0], "1", "700000")),
		"tanpa baris":       correction("EXTERNAL", nil),
	} {
		if r := b.owner.Post(path, body); r.Status != 422 {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	// Retur sesudah koreksi memakai harga baru; setelah diretur tidak bisa dikoreksi.
	ret := b.owner.Post("/api/v1/purchases/"+id+"/returns", returnBody("140000", nil, transfer("140000"), giveBack(items[0], "1")))
	if ret.Status != 201 || ret.Str("data", "refund_rp") != "140000" {
		t.Fatalf("retur: %d %s", ret.Status, ret.Body)
	}
	b.errCode(b.owner.Post(path, correction("EXTERNAL", nil, fix(items[0], "1", "700000"))), 409, "LINE_RETURNED")
	b.reconciled()
}

func TestCostCorrectionSharesStockAndClamps(t *testing.T) {
	b := newBuyer(t)
	// Dua baris produk sama (Q = 1000), tersisa 400: masing-masing hanya 40%.
	id, items := b.buy("5", "750000", "750000")
	b.take("6")
	r := b.owner.Post("/api/v1/purchases/"+id+"/corrections",
		correction("EXTERNAL", nil, fix(items[0], "850000", "750000"), fix(items[1], "850000", "750000")))
	if r.Status != 201 || r.Str("data", "delta_rp") != "200000" || r.Str("data", "inventory_delta_rp") != "80000" {
		t.Fatalf("berbagi: %d %s", r.Status, r.Body)
	}
	if _, value := b.stock(); value != "680000" {
		t.Fatalf("nilai: %s", value)
	}
	// Nilai persediaan tidak boleh negatif: kelebihannya menjadi selisih.
	b.take("2") // tersisa 200 sachet
	_, before := b.stock()
	r = b.owner.Post("/api/v1/purchases/"+id+"/corrections",
		correction("EXTERNAL", nil, fix(items[0], "0", "850000"), fix(items[1], "0", "850000")))
	if r.Status != 201 || r.Str("data", "inventory_delta_rp") != "-"+before {
		t.Fatalf("penahan: %s (nilai sebelum %s)", r.Body, before)
	}
	if qty, value := b.stock(); qty != "200" || value != "0" {
		t.Fatalf("setelah: %s %s", qty, value)
	}
	// Stok habis: seluruhnya selisih.
	b.take("2")
	r = b.owner.Post("/api/v1/purchases/"+id+"/corrections", correction("EXTERNAL", nil, fix(items[0], "5000", "0")))
	if r.Status != 201 || r.Str("data", "inventory_delta_rp") != "0" || r.Str("data", "delta_rp") != "5000" {
		t.Fatalf("stok nol: %d %s", r.Status, r.Body)
	}
	b.reconciled()
}

func TestPurchaseReturn(t *testing.T) {
	b := newBuyer(t)
	shop := testkit.NewShop(b.a)
	first, items := b.buy("5", "750000")
	b.buy("5", "1000000") // rata-rata menjadi 1750 per sachet
	path := "/api/v1/purchases/" + first + "/returns"

	preview := b.owner.Do("POST", path+"/preview", JSON{"items": []JSON{giveBack(items[0], "1")}})
	if preview.Status != 200 || preview.Str("data", "refund_rp") != "150000" {
		t.Fatalf("pratinjau: %d %s", preview.Status, preview.Body)
	}
	drawerRefund := []JSON{{"method": "CASH", "amount_rp": "150000", "cash_source": "REGISTER"}}
	r := b.owner.Post(path, returnBody("150000", shop.Shift, drawerRefund, giveBack(items[0], "1")))
	if r.Status != 201 || r.Str("data", "number") != "PR-000001" || r.Str("data", "refund_rp") != "150000" || r.Str("data", "stock_value_rp") != "175000" {
		t.Fatalf("retur: %d %s", r.Status, r.Body)
	}
	if qty, value := b.stock(); qty != "900" || value != "1575000" {
		t.Fatalf("stok: %s %s", qty, value)
	}
	if got := shop.Cashier.Do("GET", "/api/v1/cashier/sessions/"+shop.Shift, nil).Str("data", "expected_cash_rp"); got != "350000" {
		t.Fatalf("laci: %s", got)
	}

	b.errCode(b.owner.Post(path, returnBody("1", nil, transfer("1"), giveBack(items[0], "1"))), 409, "PURCHASE_CHANGED")
	if r := b.owner.Post(path, returnBody("750000", nil, transfer("750000"), giveBack(items[0], "5"))); r.Status != 422 {
		t.Fatalf("melebihi: %d %s", r.Status, r.Body)
	}

	// ADMIN perlu role KOREKSI, dan tidak melihat nilai stok.
	if r := b.a.As("ADMIN").Post(path, returnBody("150000", nil, transfer("150000"), giveBack(items[0], "1"))); r.Status != 403 {
		t.Fatalf("admin: %d", r.Status)
	}
	officer := b.a.As("ADMIN", "KOREKSI")
	r = officer.Post(path, returnBody("150000", nil, transfer("150000"), giveBack(items[0], "1")))
	if r.Status != 201 || strings.Contains(r.Body, "stock_value") {
		t.Fatalf("koreksi: %d %s", r.Status, r.Body)
	}
	if r := officer.Do("GET", "/api/v1/purchases/"+first, nil); r.Len("data", "returns") != 2 || strings.Contains(r.Body, "stock_value") ||
		r.Str("data", "items", 0, "returned_qty") != "2" {
		t.Fatalf("rincian: %s", r.Body)
	}

	// Sisa 3 dus: dua permintaan bersamaan, tepat satu berhasil.
	var wg sync.WaitGroup
	status := make([]int, 2)
	for i := range status {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status[i] = b.owner.Post(path, returnBody("450000", nil, transfer("450000"), giveBack(items[0], "3"))).Status
		}()
	}
	wg.Wait()
	if status[0]+status[1] != 201+422 {
		t.Fatalf("bersamaan: %v", status)
	}
	b.reconciled()
}

func TestPurchaseReturnPackagesAndBonus(t *testing.T) {
	b := newBuyer(t)
	id, items := b.buy("1", "150000", "0") // baris kedua bonus
	path := "/api/v1/purchases/" + id + "/returns"
	bonus := b.owner.Post(path, returnBody("0", nil, nil, giveBack(items[1], "1")))
	if bonus.Status != 201 || bonus.Str("data", "refund_rp") != "0" || bonus.Str("data", "stock_value_rp") != "75000" || bonus.Len("data", "payments") != 0 {
		t.Fatalf("bonus: %d %s", bonus.Status, bonus.Body)
	}
	// Dus yang sudah dibuka tidak bisa diretur sebagai dus.
	open := b.owner.Post("/api/v1/inventory/unpacks", JSON{"reason": "buka", "confirmed": true, "steps": []JSON{{
		"parent_product_unit_id": b.coffee.PU[2], "parent_quantity": "1", "child_product_unit_id": b.coffee.PU[1],
		"expected_inventory_version": b.owner.InventoryVersion(b.coffee.ID)}}})
	if open.Status != 201 {
		t.Fatalf("buka: %d %s", open.Status, open.Body)
	}
	b.errCode(b.owner.Post(path, returnBody("150000", nil, transfer("150000"), giveBack(items[0], "1"))), 409, "PACKAGE_UNAVAILABLE")
	b.reconciled()
}
