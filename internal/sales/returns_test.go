package sales_test

import (
	"sync"
	"testing"

	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/sales"
	"github.com/pos/backend/internal/testkit"
)

type returnShop struct {
	testkit.Shop
	t      *testing.T
	coffee testkit.Product
	saleID string
	// id baris nota: sachet (3 @2000), renceng (2 @18000), dus (1 @165000).
	item [3]string
}

// sold: nota campuran 207000, HPP 184500. Laci 200000 + 207000 = 407000.
func sold(t *testing.T) returnShop {
	shop, coffee := stocked(t)
	sale := shop.Sell(mixedCart(coffee)...)
	if sale.Status != 201 {
		t.Fatalf("jual: %d %s", sale.Status, sale.Body)
	}
	s := returnShop{Shop: shop, t: t, coffee: coffee, saleID: sale.Str("data", "id")}
	detail := shop.Owner.Do("GET", "/api/v1/sales/"+s.saleID, nil)
	for i := range s.item {
		s.item[i] = detail.Str("data", "items", i, "id")
	}
	if s.item[2] == "" {
		t.Fatalf("id baris: %s", detail.Body)
	}
	return s
}

func back(item, qty, condition string) JSON {
	return JSON{"sale_item_id": item, "quantity": qty, "condition": condition}
}

func (s returnShop) body(total string, shift any, payments []JSON, items ...JSON) JSON {
	return JSON{"reason": "pembeli batal", "items": items, "expected_total_rp": total, "cashier_session_id": shift, "payments": payments}
}

func (s returnShop) cashBody(total string, items ...JSON) JSON {
	return s.body(total, s.Shift, []JSON{{"method": "CASH", "amount_rp": total}}, items...)
}

func (s returnShop) post(body JSON) testkit.Response {
	return s.Owner.Post("/api/v1/sales/"+s.saleID+"/returns", body)
}

func (s returnShop) drawer() string {
	return s.Cashier.Do("GET", "/api/v1/cashier/sessions/"+s.Shift, nil).Str("data", "expected_cash_rp")
}

func (s returnShop) stock() (qty, value, renceng string) {
	r := s.Owner.Do("GET", "/api/v1/inventory/"+s.coffee.ID, nil)
	for i := range r.Len("data", "buckets") {
		if r.Str("data", "buckets", i, "product_unit_id") == s.coffee.PU[1] {
			renceng = r.Str("data", "buckets", i, "quantity")
		}
	}
	return r.Str("data", "base_qty"), r.Str("data", "value_rp"), renceng
}

func (s returnShop) count(table string) (n int) {
	if err := s.App.Owner.QueryRow(s.t.Context(), `SELECT count(*) FROM `+table).Scan(&n); err != nil {
		s.t.Fatal(err)
	}
	return n
}

func (s returnShop) reconciled() {
	s.t.Helper()
	got, err := inventory.Reconcile(s.App.Ctx(), s.App.Pool, sales.Checks...)
	if err != nil || len(got) != 0 {
		s.t.Fatalf("rekonsiliasi: %v %v", got, err)
	}
}

func TestSaleReturn(t *testing.T) {
	s := sold(t)
	path := "/api/v1/sales/" + s.saleID + "/returns"
	preview := s.Owner.Do("POST", path+"/preview", JSON{"items": []JSON{back(s.item[1], "1", "SELLABLE")}})
	if preview.Status != 200 || preview.Str("data", "total_rp") != "18000" || preview.Str("data", "items", 0, "refund_rp") != "18000" {
		t.Fatalf("pratinjau: %d %s", preview.Status, preview.Body)
	}
	// Harga naik sesudah penjualan: retur tetap memakai harga nota.
	if r := s.Owner.Do("PATCH", "/api/v1/products/"+s.coffee.ID+"/units/"+s.coffee.PU[1]+"/price",
		JSON{"selling_price_rp": "19000", "reason": "naik"}, "If-Match", "1"); r.Status != 200 {
		t.Fatalf("harga: %d %s", r.Status, r.Body)
	}
	qty, value, renceng := s.stock()
	if qty != "377" || value != "565500" || renceng != "7" || s.drawer() != "407000" {
		t.Fatalf("awal: %s %s %s %s", qty, value, renceng, s.drawer())
	}

	good := s.post(s.cashBody("18000", back(s.item[1], "1", "SELLABLE")))
	if good.Status != 201 || good.Str("data", "number") != "SR-000001" || good.Str("data", "total_rp") != "18000" ||
		good.Str("data", "items", 0, "refund_rp") != "18000" || good.Str("data", "payments", 0, "method") != "CASH" || contains(good.Body, "cogs") {
		t.Fatalf("retur: %d %s", good.Status, good.Body)
	}
	qty, value, renceng = s.stock()
	if qty != "387" || value != "580500" || renceng != "8" || s.drawer() != "389000" {
		t.Fatalf("setelah retur: %s %s %s %s", qty, value, renceng, s.drawer())
	}

	// Rusak: uang keluar, stok tetap, kerugian = HPP baris.
	damaged := s.post(s.cashBody("2000", back(s.item[0], "1", "DAMAGED")))
	if damaged.Status != 201 {
		t.Fatalf("rusak: %d %s", damaged.Status, damaged.Body)
	}
	if q, v, _ := s.stock(); q != "387" || v != "580500" {
		t.Fatalf("rusak mengubah stok: %s %s", q, v)
	}
	var loss, cogs int64
	if err := s.App.Owner.QueryRow(t.Context(), `SELECT loss_rp,cogs_rp FROM sale_returns WHERE number='SR-000002'`).Scan(&loss, &cogs); err != nil || loss != 1500 || cogs != 1500 {
		t.Fatalf("kerugian: %d %d %v", loss, cogs, err)
	}

	detail := s.Owner.Do("GET", "/api/v1/sales/"+s.saleID, nil)
	if detail.Str("data", "items", 1, "returned_qty") != "1" || detail.Len("data", "returns") != 2 ||
		detail.Str("data", "returns", 0, "number") != "SR-000001" || detail.Str("data", "total_rp") != "207000" {
		t.Fatalf("rincian: %s", detail.Body)
	}

	// Satu baris dibagi dua kondisi dihitung kumulatif; sisa sachet tinggal 2.
	split := []JSON{back(s.item[0], "1", "SELLABLE"), back(s.item[0], "1", "DAMAGED")}
	if r := s.post(s.cashBody("4000", split...)); r.Status != 201 {
		t.Fatalf("dibagi: %d %s", r.Status, r.Body)
	}
	if r := s.post(s.cashBody("2000", back(s.item[0], "1", "SELLABLE"))); r.Status != 422 {
		t.Fatalf("melebihi: %d %s", r.Status, r.Body)
	}
	if r := s.post(s.cashBody("36000", back(s.item[1], "1", "SELLABLE"), back(s.item[1], "1", "SELLABLE"))); r.Status != 422 {
		t.Fatalf("melebihi dalam satu dokumen: %d %s", r.Status, r.Body)
	}
	s.reconciled()
}

func TestSaleReturnRejections(t *testing.T) {
	s := sold(t)
	one := back(s.item[1], "1", "SELLABLE")
	code(t, s.post(s.cashBody("19000", one)), 409, "RETURN_CHANGED")
	code(t, s.post(s.body("18000", s.Shift, []JSON{{"method": "CASH", "amount_rp": "17000"}}, one)), 422, "PAYMENT_MISMATCH")
	for name, body := range map[string]JSON{
		"tunai tanpa shift": s.body("18000", nil, []JSON{{"method": "CASH", "amount_rp": "18000"}}, one),
		"shift tanpa tunai": s.body("18000", s.Shift, []JSON{{"method": "QRIS", "amount_rp": "18000", "external_reference": "q"}}, one),
		"kondisi salah":     s.cashBody("18000", back(s.item[1], "1", "BAGUS")),
		"pecahan kemasan":   s.cashBody("9000", back(s.item[1], "0.5", "SELLABLE")),
		"baris asing":       s.cashBody("18000", back("00000000-0000-0000-0000-000000000001", "1", "SELLABLE")),
		"tanpa baris":       s.cashBody("18000"),
	} {
		if r := s.post(body); r.Status != 422 {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	noReason := s.cashBody("18000", one)
	noReason["reason"] = " "
	if r := s.post(noReason); r.Status != 422 {
		t.Errorf("tanpa alasan: %d", r.Status)
	}
	if r := s.Cashier.Post("/api/v1/sales/"+s.saleID+"/returns", s.cashBody("18000", one)); r.Status != 403 {
		t.Errorf("kasir: %d", r.Status)
	}
	// Laci tidak cukup: tidak ada yang tercatat.
	if r := s.Owner.Post("/api/v1/cash-entries", JSON{"cashier_session_id": s.Shift, "kind": "OWNER_DRAW", "amount_rp": "406000", "note": "ambil"}); r.Status != 201 {
		t.Fatalf("ambil: %s", r.Body)
	}
	code(t, s.post(s.cashBody("18000", one)), 409, "INSUFFICIENT_DRAWER_CASH")
	if q, _, _ := s.stock(); q != "377" || s.count("sale_returns") != 0 || s.drawer() != "1000" {
		t.Fatalf("berubah: %s %d %s", q, s.count("sale_returns"), s.drawer())
	}
	// QRIS tidak butuh shift; produk nonaktif tetap boleh diretur.
	if _, err := s.App.Owner.Exec(t.Context(), `UPDATE products SET is_active=false`); err != nil {
		t.Fatal(err)
	}
	qris := s.body("18000", nil, []JSON{{"method": "QRIS", "amount_rp": "18000", "external_reference": "rf-1"}}, one)
	if r := s.post(qris); r.Status != 201 || r.Str("data", "payments", 0, "external_reference") != "rf-1" || s.drawer() != "1000" {
		t.Fatalf("qris: %d %s", r.Status, r.Body)
	}
	s.reconciled()
}

func TestReturnRecipeBlocked(t *testing.T) {
	shop := testkit.NewShop(testkit.NewApp(t))
	kopiSusu := shop.Owner.RecipeProduct()
	// Jual 1 unit RECIPE (tanpa resep, COGS=0).
	sale := shop.Sell(testkit.Line{Unit: kopiSusu.PU[0], Qty: "1"})
	if sale.Status != 201 {
		t.Fatalf("jual: %d %s", sale.Status, sale.Body)
	}
	saleID := sale.Str("data", "id")
	detail := shop.Owner.Do("GET", "/api/v1/sales/"+saleID, nil)
	itemID := detail.Str("data", "items", 0, "id")
	// Retur produk RECIPE harus ditolak 422 RECIPE_RETURN_NOT_ALLOWED.
	body := JSON{
		"reason":            "coba",
		"items":             []JSON{back(itemID, "1", "SELLABLE")},
		"expected_total_rp": "5000",
		"payments":          []JSON{{"method": "QRIS", "amount_rp": "5000", "external_reference": "rf-recipe-1"}},
	}
	code(t, shop.Owner.Post("/api/v1/sales/"+saleID+"/returns", body), 422, "RECIPE_RETURN_NOT_ALLOWED")
}

func TestSaleReturnByOtherUserAndRetries(t *testing.T) {
	s := sold(t)
	officer := s.App.As("CASHIER", "RETUR")
	path := "/api/v1/sales/" + s.saleID + "/returns"
	body := s.cashBody("18000", back(s.item[1], "1", "SELLABLE"))
	key := testkit.Key()
	first := officer.Do("POST", path, body, "Idempotency-Key", key)
	again := officer.Do("POST", path, body, "Idempotency-Key", key)
	if first.Status != 201 || again.Body != first.Body || s.count("sale_returns") != 1 {
		t.Fatalf("ulang: %d %s | %s", first.Status, first.Body, again.Body)
	}
	otherSale := s.Sell(line(s.coffee.PU[0], "1")).Str("data", "id")
	code(t, officer.Do("POST", "/api/v1/sales/"+otherSale+"/returns", body, "Idempotency-Key", key), 409, "IDEMPOTENCY_CONFLICT")

	// Sisa renceng tinggal 1: dua permintaan bersamaan, tepat satu berhasil.
	var wg sync.WaitGroup
	status := make([]int, 2)
	for i := range status {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status[i] = s.post(s.cashBody("18000", back(s.item[1], "1", "DAMAGED"))).Status
		}()
	}
	wg.Wait()
	if status[0]+status[1] != 201+422 || s.count("sale_returns") != 2 {
		t.Fatalf("bersamaan: %v, %d retur", status, s.count("sale_returns"))
	}
	s.reconciled()

	// Shift ditutup: retur tunai ditolak.
	s.Cashier.CloseShift(s.Shift, s.drawer(), "")
	code(t, s.post(s.cashBody("2000", back(s.item[0], "1", "SELLABLE"))), 409, "SHIFT_CLOSED")
}
