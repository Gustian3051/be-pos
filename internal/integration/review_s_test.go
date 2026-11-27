package integration

import (
	"net/http"
	"testing"
	"time"
)

// orderTwo membuat PO dua baris dan mengembalikan ID item sesuai urutan produk.
func (s *store) orderTwo(a, b product, qty, cost int64) (string, string, string) {
	s.t.Helper()
	line := func(p product) map[string]any {
		return map[string]any{"product_unit_id": p.unit, "quantity_milli": qty * 1000, "unit_cost": cost}
	}
	id := s.must("POST", "/purchases", s.owner, map[string]any{"supplier_id": s.supplier(), "items": []any{line(a), line(b)}}).Data["id"].(string)
	item := func(p product) string {
		return s.text(`SELECT id::text FROM purchase_items WHERE purchase_id=$1 AND product_id=$2`, id, p.id)
	}
	return id, item(a), item(b)
}

func TestReviewSUnreceivedItemsCannotBeReturnedAfterClose(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	a, b := s.product(1000), s.product(1000)
	s.stock(b, 10)
	id, itemA, itemB := s.orderTwo(a, b, 5, 2000)
	s.receive(purchase{id: id, item: itemA}, 5)
	e.must("POST", "/purchases/"+id+"/close", s.owner, nil)
	rejected(t, s.returnPurchase(purchase{id: id, item: itemB}, 5000, "payable", nil), "retur barang yang tidak pernah datang")
	equal(t, s.balance(b), 10000, "stok B utuh")
}

func TestReviewSPartialReceiptReturnRestoresAverageCost(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(5000)
	s.buy(p, 10, 1000, nil)
	order := s.order(p, 10, 3000, nil)
	s.receive(order, 5)
	status(t, s.returnPurchase(order, 5000, "payable", nil), http.StatusCreated, "retur yang diterima")
	// Rata-rata disimpan terpotong, sehingga bisa selisih satu.
	if got := e.count(`SELECT average_cost_per_base_milli FROM product_costs WHERE product_id=$1`, p.id); got < 999 || got > 1000 {
		t.Errorf("HPP kembali: %d, ingin sekitar 1000", got)
	}
}

func TestReviewSClosePrepaidOrder(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(5000)
	order := s.order(p, 10, 1000, map[string]any{"paid_amount": 8000, "payment_method": "transfer"})
	s.receive(order, 4)
	status(t, e.do("POST", "/purchases/"+order.id+"/close", s.owner, nil), http.StatusOK, "tutup PO berbayar muka")
	equal(t, e.count(`SELECT COALESCE(sum(balance),0)::bigint FROM payables WHERE purchase_id=$1`, order.id), 0, "hutang habis")
	supplier := e.text(`SELECT supplier_id::text FROM purchases WHERE id=$1`, order.id)
	equal(t, e.count(`SELECT COALESCE(sum(balance),0)::bigint FROM supplier_receivables WHERE supplier_id=$1`, supplier), 4000, "kelebihan bayar jadi piutang pemasok")
}

func TestReviewSBackdatingDoesNotSellExpiredStock(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000, map[string]any{"track_batch": true})
	s.addBatch(p, 5, "LEWAT", time.Now().AddDate(0, 0, -2))
	past := time.Now().Add(-71 * time.Hour)
	r := e.do("POST", "/sales", s.owner, s.saleBody(p, 1, 1000, "qris", map[string]any{"business_at": past}))
	status(t, r, http.StatusConflict, "online dengan waktu mundur")
	equal(t, r.Code, "batch_expired", "kode")
}

func TestReviewSProductUpdateValidationAndAudit(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000, map[string]any{"barcode": "LAMA-" + short()})
	old := e.text(`SELECT barcode FROM products WHERE id=$1`, p.id)
	e.exec(`UPDATE products SET sku='sku lama berspasi' WHERE id=$1`, p.id)
	r := e.do("PUT", "/products/"+p.id, s.owner, map[string]any{"status": "inactive", "version": s.version("products", p.id)})
	status(t, r, http.StatusOK, "ubah status produk ber-SKU lama")
	equal(t, e.text(`SELECT sku FROM products WHERE id=$1`, p.id), "sku lama berspasi", "SKU tidak diubah diam-diam")
	status(t, e.do("PUT", "/products/"+p.id, s.owner, map[string]any{"barcode": "BARU-" + short(), "version": s.version("products", p.id)}), http.StatusOK, "ganti barcode")
	equal(t, e.text(`SELECT before_data->>'barcode' FROM audit_logs WHERE store_id=$1 AND action='product.update' ORDER BY id DESC LIMIT 1`, s.id), old, "nilai sebelum")
}

func TestReviewSDeactivationHitsTheRightAccount(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	id, username := s.employee("cashier", nil)
	other := s.user("cashier")
	otherID := e.text(`SELECT id::text FROM users WHERE username=$1`, other)
	status(t, e.do("PUT", "/employees/"+id, s.owner, map[string]any{"status": "inactive", "user_id": otherID, "version": s.version("employees", id)}), http.StatusOK, "nonaktif sambil ganti akun")
	equal(t, e.text(`SELECT status FROM users WHERE username=$1`, username), "inactive", "akun lama")

	_, created := s.employee("cashier", map[string]any{"status": "inactive"})
	equal(t, e.text(`SELECT status FROM users WHERE username=$1`, created), "inactive", "dibuat nonaktif")
}
