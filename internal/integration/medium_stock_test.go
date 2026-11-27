package integration

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestS22S23CashPaymentsNeedOwnDeviceShift(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(100000)
	s.stock(p, 10)
	other := e.token(s.username, "komputer-lain")
	foreignShift := s.openShift(other)
	v := s.sell(p, 1, 100000, "debt", map[string]any{"customer_id": s.customer()})
	receivable := e.text(`SELECT id::text FROM receivables WHERE sale_id=$1`, v.id)
	rejected(t, e.do("POST", "/receivables/"+receivable+"/payments", s.owner, map[string]any{"amount": 1000, "method": "cash", "shift_id": foreignShift}), "piutang ke laci komputer lain")
	bought := s.buy(p, 1, 5000, nil)
	payable := e.text(`SELECT id::text FROM payables WHERE purchase_id=$1`, bought.id)
	rejected(t, e.do("POST", "/payables/"+payable+"/payments", s.owner, map[string]any{"amount": 1000, "method": "cash", "shift_id": foreignShift}), "hutang dari laci komputer lain")
	own := s.openShift(s.owner)
	status(t, e.do("POST", "/payables/"+payable+"/payments", s.owner, map[string]any{"amount": 1000, "method": "cash", "shift_id": own}), http.StatusCreated, "laci sendiri")
}

func TestS24S25S26SupplierAndPurchaseDetails(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000, map[string]any{"minimum_stock_milli": 5000})
	numbers := map[string]bool{}
	for i := 0; i < 20; i++ {
		b := s.buy(p, 1, 100, nil)
		numbers[e.text(`SELECT number FROM purchases WHERE id=$1`, b.id)] = true
	}
	equal(t, len(numbers), 20, "nomor unik")

	code := "S" + short()
	id := s.must("POST", "/suppliers", s.owner, map[string]any{"code": code, "name": "Asal"}).Data["id"].(string)
	e.exec(`UPDATE suppliers SET status='inactive' WHERE id=$1`, id)
	version := e.count(`SELECT version FROM suppliers WHERE id=$1`, id)
	r := e.do("PUT", "/suppliers/"+id, s.owner, map[string]any{"code": code, "name": "Baru", "version": version})
	status(t, r, http.StatusOK, "update tanpa status")
	equal(t, e.text(`SELECT status FROM suppliers WHERE id=$1`, id), "inactive", "status dipertahankan")
	status(t, e.do("PUT", "/suppliers/"+id, s.owner, map[string]any{"code": code, "name": "Lama", "version": version}), http.StatusConflict, "versi usang")
	status(t, e.do("POST", "/suppliers", s.owner, map[string]any{"code": code, "name": "Kembar"}), http.StatusConflict, "kode ganda")

	low := s.product(1000, map[string]any{"minimum_stock_milli": 100000})
	body := string(e.must("GET", "/purchases/suggestions?limit=100", s.owner, nil).Body)
	if !strings.Contains(body, low.id) {
		t.Errorf("saran pembelian tidak memuat UUID teks: %s", body)
	}
}

func (s *store) order(p product, qty, unitCost int64, extra map[string]any) purchase {
	s.t.Helper()
	body := map[string]any{"supplier_id": s.supplier(), "items": []any{map[string]any{"product_unit_id": p.unit, "quantity_milli": qty * 1000, "unit_cost": unitCost}}}
	for k, v := range extra {
		body[k] = v
	}
	id := s.must("POST", "/purchases", s.owner, body).Data["id"].(string)
	return purchase{id: id, item: s.text(`SELECT id::text FROM purchase_items WHERE purchase_id=$1`, id)}
}

func (s *store) receive(b purchase, qty int64) {
	s.t.Helper()
	s.must("POST", "/purchases/"+b.id+"/receive", s.owner, map[string]any{"items": []any{map[string]any{"purchase_item_id": b.item, "quantity_milli": qty * 1000}}})
}

func TestS27CancelAndClosePurchaseOrders(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	wrong := s.order(p, 10, 10000, nil)
	status(t, e.do("POST", "/purchases/"+wrong.id+"/cancel", s.owner, nil), http.StatusOK, "batal PO")
	equal(t, e.text(`SELECT status FROM purchases WHERE id=$1`, wrong.id), "cancelled", "status")
	equal(t, e.count(`SELECT COALESCE(sum(balance),0)::bigint FROM payables WHERE purchase_id=$1 AND status='open'`, wrong.id), 0, "hutang batal")

	partial := s.order(p, 10, 10000, nil)
	s.receive(partial, 4)
	rejected(t, e.do("POST", "/purchases/"+partial.id+"/cancel", s.owner, nil), "batal setelah diterima")
	status(t, s.returnPurchase(partial, 1000, "payable", nil), http.StatusCreated, "retur barang dari PO parsial")
	rejected(t, s.returnPurchase(partial, 4000, "payable", nil), "retur melebihi yang diterima")
	status(t, e.do("POST", "/purchases/"+partial.id+"/close", s.owner, nil), http.StatusOK, "tutup PO")
	equal(t, e.text(`SELECT status FROM purchases WHERE id=$1`, partial.id), "received", "status")
	equal(t, e.count(`SELECT balance FROM payables WHERE purchase_id=$1`, partial.id), 30000, "hutang = diterima - retur")
}

func TestS28AverageCostSurvivesEmptyStock(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(20000)
	b := s.buy(p, 5, 9000, nil)
	status(t, s.returnPurchase(b, 5000, "payable", nil), http.StatusCreated, "retur semua")
	equal(t, e.count(`SELECT average_cost_per_base_milli FROM product_costs WHERE product_id=$1`, p.id), 9000, "HPP terakhir dipertahankan")
}

func TestS29InventoryAdjustmentRules(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	adjust := func(p product, kind string, qty int64, extra map[string]any) response {
		body := map[string]any{"id": uuid.NewString(), "product_id": p.id, "movement_type": kind, "quantity_milli": qty, "reason": "uji aturan"}
		for k, v := range extra {
			body[k] = v
		}
		return e.do("POST", "/inventory/adjustments", s.owner, body)
	}
	service := s.product(1000, map[string]any{"product_kind": "service"})
	rejected(t, adjust(service, "adjustment", 1000, nil), "stok jasa")
	rejected(t, e.do("POST", "/inventory/opnames", s.owner, map[string]any{"items": []any{map[string]any{"product_id": service.id, "physical_quantity_milli": 1000}}}), "opname jasa")
	p := s.product(1000)
	rejected(t, adjust(p, "adjustment", 1000, map[string]any{"batch_number": "B"}), "batch pada produk tanpa batch")
	rejected(t, adjust(p, "opening", -1000, nil), "stok awal negatif")
	status(t, adjust(p, "opening", 1000, nil), http.StatusCreated, "stok awal")
	rejected(t, adjust(p, "opening", 1000, nil), "stok awal dua kali")
}

func TestS30S31S32ReportsAreConsistent(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(100000)
	s.stock(p, 10)
	v := s.sell(p, 1, 90000, "qris", map[string]any{"transaction_discount": 10000})
	status(t, s.returnSale(v, 1000, "qris", nil), http.StatusCreated, "retur penuh")
	body := string(e.must("GET", "/reports/products", s.owner, nil).Body)
	if !strings.Contains(body, `"sales_total":0`) {
		t.Errorf("penjualan produk setelah retur penuh harus 0: %s", body)
	}
	debt := s.sell(p, 1, 100000, "debt", map[string]any{"customer_id": s.customer()})
	status(t, s.void(debt.id), http.StatusCreated, "void utang")
	returned := s.sell(p, 1, 100000, "debt", map[string]any{"customer_id": s.customer()})
	status(t, s.returnSale(returned, 1000, "debt", nil), http.StatusCreated, "retur utang")
	payments := e.must("GET", "/reports/sales-summary", s.owner, nil).Data["payments"].(map[string]any)
	if payments["debt"] != nil && num(payments["debt"]) != 0 {
		t.Errorf("utang yang batal/diretur masih tercatat: %v", payments)
	}

	menuIngredient := s.product(0, map[string]any{"product_kind": "ingredient"})
	s.stock(menuIngredient, 100)
	e.exec(`UPDATE product_costs SET average_cost_per_base_milli=1000 WHERE product_id=$1`, menuIngredient.id)
	menu := s.product(5000, map[string]any{"product_kind": "menu", "recipe": map[string]any{"yield_quantity_milli": 1000, "items": []any{map[string]any{"ingredient_product_id": menuIngredient.id, "quantity_milli": 2000}}}})
	before := num(e.must("GET", "/reports/sales-summary", s.owner, nil).Data["cogs"])
	meal := s.sell(menu, 1, 5000, "qris", nil)
	cost := e.count(`SELECT cost_total FROM sales WHERE id=$1`, meal.id)
	status(t, s.returnSale(meal, 1000, "qris", nil), http.StatusCreated, "retur menu")
	equal(t, num(e.must("GET", "/reports/sales-summary", s.owner, nil).Data["cogs"]), before+cost, "HPP menu tidak dibalik")
}

func TestS33ReportPeriodValidation(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	s.stock(p, 10)
	s.sell(p, 1, 1000, "qris", nil)
	jakarta := time.FixedZone("WIB", 7*3600)
	today := time.Now().In(jakarta).Format("2006-01-02")
	r := e.must("GET", "/reports/sales-summary?from="+today+"&to="+today, s.owner, nil)
	equal(t, num(r.Data["net_sales"]), 1000, "tanggal memakai zona toko")
	status(t, e.do("GET", "/reports/sales-summary?from=kemarin", s.owner, nil), http.StatusUnprocessableEntity, "format salah")
	status(t, e.do("GET", "/reports/sales-summary?from=2026-02-02&to=2026-02-01", s.owner, nil), http.StatusUnprocessableEntity, "rentang terbalik")
	status(t, e.do("GET", "/reports/export/sales?from=salah", s.owner, nil), http.StatusUnprocessableEntity, "export")
}

func TestS34S35S36CSVOutput(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000, map[string]any{"name": "=HYPERLINK(1)"})
	e.exec(`UPDATE product_units SET barcode='899CSV' WHERE id=$1`, p.unit)
	e.exec(`UPDATE stores SET allow_negative_stock=true WHERE id=$1`, s.id)
	s.sell(p, 1, 1000, "qris", nil)
	e.exec(`UPDATE stock_movements SET quantity_milli=-500,balance_after_milli=-500 WHERE product_id=$1`, p.id)
	csvBody := func(path string) string {
		r := e.do("GET", path, s.owner, nil)
		status(t, r, http.StatusOK, path)
		return string(r.Body)
	}
	if body := csvBody("/reports/prices?format=csv"); !strings.Contains(body, "899CSV") || strings.Contains(body, "0xc") {
		t.Errorf("barcode CSV: %s", body)
	}
	body := csvBody("/reports/inventory?format=csv")
	if !strings.Contains(body, "-0.5") {
		t.Errorf("tanda minus hilang: %s", body)
	}
	if !strings.Contains(body, "'=HYPERLINK") {
		t.Errorf("formula tidak dinetralkan: %s", body)
	}
}
