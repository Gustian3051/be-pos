package integration

import (
	"net/http"
	"sync"
	"testing"

	"github.com/google/uuid"
)

func (s *store) void(id string) response {
	return s.do("POST", "/sales/"+id+"/void", s.owner, map[string]any{"reason": "salah input"})
}

func TestK1VoidRestoresStock(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(10000)
	s.stock(p, 10)
	shift := s.openShift(s.owner)
	v := s.sell(p, 2, 20000, "cash", map[string]any{"shift_id": shift})
	status(t, s.void(v.id), http.StatusCreated, "void")
	equal(t, s.balance(p), 10000, "stok setelah void")
	equal(t, e.count(`SELECT COALESCE(sum(amount),0)::bigint FROM payments WHERE sale_id=$1 AND direction='out' AND shift_id=$2`, v.id, shift), 20000, "uang keluar")
}

func TestT06VoidRefundsFromCurrentShift(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(10000)
	s.stock(p, 10)
	first := s.openShift(s.owner)
	v := s.sell(p, 1, 10000, "cash", map[string]any{"shift_id": first})
	s.closeShift(s.owner, first)

	r := s.void(v.id)
	status(t, r, http.StatusConflict, "void tunai tanpa sif aktif")
	equal(t, r.Code, "shift_required", "kode")

	second := s.openShift(s.owner)
	status(t, s.void(v.id), http.StatusCreated, "void dengan sif aktif")
	equal(t, e.count(`SELECT count(*) FROM payments WHERE sale_id=$1 AND direction='out' AND shift_id=$2`, v.id, second), 1, "refund pada sif berjalan")
	equal(t, e.count(`SELECT count(*) FROM payments WHERE sale_id=$1 AND direction='out' AND shift_id=$2`, v.id, first), 0, "refund pada sif tertutup")
}

func TestT07VoidRejectsPartiallyPaidDebt(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(100000)
	s.stock(p, 10)
	v := s.sell(p, 1, 100000, "debt", map[string]any{"customer_id": s.customer()})
	receivable := e.text(`SELECT id::text FROM receivables WHERE sale_id=$1`, v.id)
	e.must("POST", "/receivables/"+receivable+"/payments", s.owner, map[string]any{"amount": 60000, "method": "transfer"})

	r := s.void(v.id)
	status(t, r, http.StatusConflict, "void piutang yang sudah dicicil")
	equal(t, r.Code, "debt_has_payments", "kode")

	unpaid := s.sell(p, 1, 100000, "debt", map[string]any{"customer_id": s.customer()})
	status(t, s.void(unpaid.id), http.StatusCreated, "void piutang belum dibayar")
	equal(t, e.count(`SELECT balance FROM receivables WHERE sale_id=$1`, unpaid.id), 0, "saldo piutang")
}

func TestK7VoidIsNotSubtractedTwice(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(100000)
	s.stock(p, 10)
	v := s.sell(p, 1, 100000, "qris", nil)
	status(t, s.void(v.id), http.StatusCreated, "void")
	data := e.must("GET", "/reports/sales-summary", s.owner, nil).Data
	equal(t, num(data["returns"]), 0, "returns")
	equal(t, num(data["net_sales"]), 0, "net_sales")
	equal(t, num(data["item_quantity_milli"]), 0, "item_quantity_milli")
	equal(t, num(data["cogs"]), 0, "cogs")
	r := e.must("GET", "/reports/products", s.owner, nil)
	if want := `"sales_total":-`; contains(r.Body, want) {
		t.Errorf("laporan produk bernilai negatif: %s", r.Body)
	}
}

func contains(body []byte, part string) bool {
	return len(part) > 0 && stringsContains(string(body), part)
}

func (s *store) returnSale(v sale, qtyMilli int64, method string, extra map[string]any) response {
	body := map[string]any{"items": []any{map[string]any{"sale_item_id": v.item, "quantity_milli": qtyMilli}}, "reason": "barang rusak", "refund_method": method}
	for k, val := range extra {
		body[k] = val
	}
	return s.do("POST", "/sales/"+v.id+"/returns", s.owner, body)
}

func TestT10FullReturnOfUnpaidDebt(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(50000)
	s.stock(p, 10)
	v := s.sell(p, 1, 50000, "debt", map[string]any{"customer_id": s.customer()})
	status(t, s.returnSale(v, 1000, "debt", nil), http.StatusCreated, "retur penuh piutang")
	equal(t, e.count(`SELECT balance FROM receivables WHERE sale_id=$1`, v.id), 0, "saldo piutang")

	bought := s.buy(p, 2, 5000, nil)
	r := e.do("POST", "/purchases/"+bought.id+"/returns", s.owner, map[string]any{"items": []any{map[string]any{"purchase_item_id": bought.item, "quantity_milli": 2000}}, "reason": "retur penuh", "settlement": "payable"})
	status(t, r, http.StatusCreated, "retur penuh hutang pembelian")
	equal(t, e.count(`SELECT balance FROM payables WHERE purchase_id=$1`, bought.id), 0, "saldo hutang")
}

func TestT11ReturnIsIdempotent(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(10000)
	s.stock(p, 10)
	v := s.sell(p, 5, 50000, "qris", nil)
	id := map[string]any{"id": uuid.NewString()}
	first := s.returnSale(v, 1000, "qris", id)
	status(t, first, http.StatusCreated, "retur pertama")
	second := s.returnSale(v, 1000, "qris", id)
	status(t, second, http.StatusCreated, "retur diulang")
	equal(t, second.Data["id"], first.Data["id"], "id retur")
	equal(t, num(second.Data["total"]), num(first.Data["total"]), "total retur")
	equal(t, s.balance(p), 6000, "stok hanya kembali sekali")
	equal(t, e.count(`SELECT count(*) FROM payments WHERE sale_id=$1 AND direction='out'`, v.id), 1, "refund sekali")

	// Header Idempotency-Key berlaku sama seperti field id.
	key := uuid.NewString()
	for i := 0; i < 2; i++ {
		r := e.do("POST", "/sales/"+v.id+"/returns", s.owner, map[string]any{"items": []any{map[string]any{"sale_item_id": v.item, "quantity_milli": 1000}}, "reason": "barang rusak", "refund_method": "qris"}, "Idempotency-Key", key)
		status(t, r, http.StatusCreated, "retur dengan header")
	}
	equal(t, s.balance(p), 7000, "stok setelah retur berheader")

	other := s.sell(p, 1, 10000, "qris", nil)
	status(t, s.returnSale(other, 1000, "qris", id), http.StatusConflict, "id retur dipakai untuk penjualan lain")
}

func TestT12SaleReturnReducesDebtBeforeRefunding(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(100000)
	s.stock(p, 10)
	shift := s.openShift(s.owner)

	unpaid := s.sell(p, 1, 100000, "debt", map[string]any{"customer_id": s.customer()})
	status(t, s.returnSale(unpaid, 1000, "cash", map[string]any{"shift_id": shift}), http.StatusCreated, "retur utang belum dibayar")
	equal(t, e.count(`SELECT count(*) FROM payments WHERE sale_id=$1 AND direction='out'`, unpaid.id), 0, "tidak ada uang keluar")
	equal(t, e.count(`SELECT balance FROM receivables WHERE sale_id=$1`, unpaid.id), 0, "piutang lunas oleh retur")

	partial := s.sell(p, 1, 100000, "debt", map[string]any{"customer_id": s.customer()})
	receivable := e.text(`SELECT id::text FROM receivables WHERE sale_id=$1`, partial.id)
	e.must("POST", "/receivables/"+receivable+"/payments", s.owner, map[string]any{"amount": 60000, "method": "transfer"})
	status(t, s.returnSale(partial, 1000, "cash", map[string]any{"shift_id": shift}), http.StatusCreated, "retur utang sebagian dibayar")
	equal(t, e.count(`SELECT COALESCE(sum(amount),0)::bigint FROM payments WHERE sale_id=$1 AND direction='out'`, partial.id), 60000, "refund hanya sebesar uang diterima")
	equal(t, e.count(`SELECT balance FROM receivables WHERE sale_id=$1`, partial.id), 0, "sisa piutang")
}

func (s *store) returnPurchase(b purchase, qtyMilli int64, settlement string, extra map[string]any) response {
	body := map[string]any{"items": []any{map[string]any{"purchase_item_id": b.item, "quantity_milli": qtyMilli}}, "reason": "barang cacat", "settlement": settlement}
	for k, v := range extra {
		body[k] = v
	}
	return s.do("POST", "/purchases/"+b.id+"/returns", s.owner, body)
}

func TestT13PurchaseReturnReducesPayableBeforeRefunding(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(20000)
	unpaid := s.buy(p, 10, 10000, nil)
	status(t, s.returnPurchase(unpaid, 3000, "transfer", nil), http.StatusCreated, "retur beli belum dibayar")
	equal(t, e.count(`SELECT count(*) FROM payments WHERE purchase_id=$1 AND direction='in'`, unpaid.id), 0, "tidak ada uang masuk")
	equal(t, e.count(`SELECT balance FROM payables WHERE purchase_id=$1`, unpaid.id), 70000, "hutang berkurang")

	// Dibayar 40rb saat beli lalu 20rb cicilan; sisa hutang 40rb.
	partial := s.buy(p, 10, 10000, map[string]any{"paid_amount": 40000, "payment_method": "transfer"})
	payable := e.text(`SELECT id::text FROM payables WHERE purchase_id=$1`, partial.id)
	e.must("POST", "/payables/"+payable+"/payments", s.owner, map[string]any{"amount": 20000, "method": "transfer"})
	status(t, s.returnPurchase(partial, 7000, "transfer", nil), http.StatusCreated, "retur melebihi sisa hutang")
	equal(t, e.count(`SELECT balance FROM payables WHERE purchase_id=$1`, partial.id), 0, "hutang habis")
	equal(t, e.count(`SELECT COALESCE(sum(amount),0)::bigint FROM payments WHERE purchase_id=$1 AND direction='in'`, partial.id), 30000, "refund = 70rb - 40rb hutang")
}

func TestT14PurchaseReturnUsesNetPriceAndLandedCost(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(20000)
	// subtotal 100rb, diskon 20rb, ongkir 10rb: dibayar 90rb, nilai persediaan 90rb.
	paid := s.buy(p, 10, 10000, map[string]any{"discount": 20000, "additional_cost": 10000, "paid_amount": 90000, "payment_method": "transfer"})
	status(t, s.returnPurchase(paid, 5000, "transfer", nil), http.StatusCreated, "retur separuh")
	equal(t, e.count(`SELECT COALESCE(sum(amount),0)::bigint FROM payments WHERE purchase_id=$1 AND direction='in'`, paid.id), 40000, "refund separuh setelah diskon, tanpa ongkir")
	equal(t, e.count(`SELECT average_cost_per_base_milli FROM product_costs WHERE product_id=$1`, p.id), 9000, "HPP sisa stok tetap harga masuk")
	status(t, s.returnPurchase(paid, 5000, "transfer", nil), http.StatusCreated, "retur sisanya")
	equal(t, e.count(`SELECT COALESCE(sum(amount),0)::bigint FROM payments WHERE purchase_id=$1 AND direction='in'`, paid.id), 80000, "total refund = nilai barang neto")
}

func TestT15FullOpnameAndBatchReconciliation(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	s.stock(s.product(1000), 5)
	batched := s.product(1000, map[string]any{"track_batch": true})
	s.stock(batched, 10, "B-1")
	status(t, e.do("POST", "/inventory/opnames", s.owner, map[string]any{"notes": "opname penuh"}), http.StatusCreated, "opname seluruh produk")
	id := e.must("POST", "/inventory/opnames", s.owner, map[string]any{"items": []any{map[string]any{"product_id": batched.id, "physical_quantity_milli": 7000}}}).Data["id"].(string)
	status(t, e.do("POST", "/inventory/opnames/"+id+"/confirm", s.owner, nil), http.StatusOK, "konfirmasi selisih kurang produk ber-batch")
	equal(t, e.count(`SELECT sum(quantity_milli)::bigint FROM stock_batches WHERE product_id=$1`, batched.id), 7000, "stok batch")
}

func TestT16OpnameKeepsSalesMadeAfterCounting(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	s.stock(p, 100)
	id := e.must("POST", "/inventory/opnames", s.owner, map[string]any{"items": []any{map[string]any{"product_id": p.id, "physical_quantity_milli": 100000}}}).Data["id"].(string)
	s.sell(p, 10, 10000, "qris", nil)
	e.must("POST", "/inventory/opnames/"+id+"/confirm", s.owner, nil)
	equal(t, s.balance(p), 90000, "stok setelah konfirmasi")

	// Opname penuh: hasil hitung diisi menyusul, dibandingkan dengan stok saat diisi.
	full := e.must("POST", "/inventory/opnames", s.owner, map[string]any{"notes": "penuh"}).Data["id"].(string)
	s.sell(p, 5, 5000, "qris", nil)
	items := map[string]any{"items": []any{map[string]any{"product_id": p.id, "physical_quantity_milli": 82000}}}
	status(t, e.do("PUT", "/inventory/opnames/"+full+"/items", s.owner, items), http.StatusOK, "isi hasil hitung")
	other := e.newStore()
	status(t, e.do("PUT", "/inventory/opnames/"+full+"/items", other.owner, items), http.StatusNotFound, "opname toko lain")
	s.sell(p, 2, 2000, "qris", nil)
	e.must("POST", "/inventory/opnames/"+full+"/confirm", s.owner, nil)
	equal(t, s.balance(p), 80000, "82 dihitung, 2 terjual sesudahnya")
	status(t, e.do("PUT", "/inventory/opnames/"+full+"/items", s.owner, items), http.StatusNotFound, "opname sudah dikonfirmasi")
}

func TestT17ConcurrentSalesOfSameProduct(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	s.stock(p, 100)
	const n = 8
	bodies := make([]map[string]any, n)
	for i := range bodies {
		bodies[i] = s.saleBody(p, 1, 1000, "qris", nil)
	}
	results := make([]response, n)
	var wg sync.WaitGroup
	for i := range bodies {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = e.do("POST", "/sales", s.owner, bodies[i])
		}(i)
	}
	wg.Wait()
	for i, r := range results {
		if r.Status != http.StatusCreated {
			t.Errorf("penjualan paralel %d: %d %s", i, r.Status, r.Body)
		}
	}
	equal(t, s.balance(p), 92000, "stok")

	// Kiriman ganda dengan ID sama menghasilkan satu penjualan.
	body := s.saleBody(p, 1, 1000, "qris", nil)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = e.do("POST", "/sales", s.owner, body)
		}(i)
	}
	wg.Wait()
	for i, r := range results {
		if r.Status != http.StatusCreated {
			t.Errorf("kiriman ganda %d: %d %s", i, r.Status, r.Body)
		}
	}
	equal(t, s.balance(p), 91000, "stok setelah kiriman ganda")
}
