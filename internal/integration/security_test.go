package integration

import (
	"net/http"
	"strings"
	"testing"

	"github.com/pos/backend/internal/config"
)

func TestT01RateLimitIgnoresSpoofedForwardedFor(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.LoginRateLimit = 2 })
	body := map[string]any{"username": "tidak-ada", "password": "salah-sekali-123"}
	var last response
	for _, ip := range []string{"1.1.1.1", "2.2.2.2", "3.3.3.3"} {
		last = e.do("POST", "/auth/login", "", body, "X-Forwarded-For", ip)
	}
	status(t, last, http.StatusTooManyRequests, "percobaan ketiga dengan X-Forwarded-For palsu")
}

func TestT01TrustedProxyStillSeparatesClients(t *testing.T) {
	// httptest memakai RemoteAddr 192.0.2.1; bila dipercaya, IP klien diambil dari header.
	e := newEnv(t, func(c *config.Config) { c.LoginRateLimit = 1; c.TrustedProxies = []string{"192.0.2.1"} })
	body := map[string]any{"username": "tidak-ada", "password": "salah-sekali-123"}
	status(t, e.do("POST", "/auth/login", "", body, "X-Forwarded-For", "1.1.1.1"), http.StatusUnauthorized, "klien pertama")
	status(t, e.do("POST", "/auth/login", "", body, "X-Forwarded-For", "2.2.2.2"), http.StatusUnauthorized, "klien kedua di balik proxy tepercaya")
}

func TestT02LongRequestIDDoesNotSuppressAudit(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	before := e.count(`SELECT count(*) FROM audit_logs WHERE store_id=$1 AND action='customer.create'`, s.id)
	r := e.do("POST", "/customers", s.owner, map[string]any{"code": "C" + short(), "name": "Audit"}, "X-Request-ID", strings.Repeat("x", 200))
	status(t, r, http.StatusCreated, "buat pelanggan")
	equal(t, e.count(`SELECT count(*) FROM audit_logs WHERE store_id=$1 AND action='customer.create'`, s.id), before+1, "baris audit")
}

func TestT03RevokedStoreRequiresApprovalForNewDevice(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	cashier := s.user("cashier")
	status(t, e.login(cashier, "kasir-a"), http.StatusOK, "perangkat pertama sebelum ada pencabutan")
	status(t, e.login(cashier, "kasir-x"), http.StatusOK, "perangkat baru sebelum ada pencabutan")

	revoked := e.text(`SELECT id::text FROM devices WHERE store_id=$1 AND code='kasir-a'`, s.id)
	e.must("POST", "/admin/devices/"+revoked+"/revoke", s.owner, nil)

	r := e.login(cashier, "kasir-a")
	status(t, r, http.StatusForbidden, "perangkat dicabut")
	equal(t, r.Code, "device_revoked", "kode")

	r = e.login(cashier, "kasir-b")
	status(t, r, http.StatusForbidden, "perangkat baru setelah pencabutan")
	equal(t, r.Code, "device_pending", "kode")
	status(t, e.login(cashier, "kasir-x"), http.StatusOK, "perangkat lama tetap bisa")
	status(t, e.login(s.username, "owner-hp-baru"), http.StatusOK, "perangkat baru milik owner")

	pending := e.text(`SELECT id::text FROM devices WHERE store_id=$1 AND code='kasir-b'`, s.id)
	cashierToken := e.token(cashier, "kasir-x")
	status(t, e.do("POST", "/admin/devices/"+pending+"/approve", cashierToken, nil), http.StatusForbidden, "kasir tidak boleh menyetujui")
	status(t, e.do("POST", "/admin/devices/"+revoked+"/approve", s.owner, nil), http.StatusNotFound, "perangkat dicabut tidak bisa disetujui")
	other := e.newStore()
	status(t, e.do("POST", "/admin/devices/"+pending+"/approve", other.owner, nil), http.StatusNotFound, "toko lain")
	e.must("POST", "/admin/devices/"+pending+"/approve", s.owner, nil)
	status(t, e.login(cashier, "kasir-b"), http.StatusOK, "setelah disetujui")
}

func TestT04RejectsForeignStoreReferences(t *testing.T) {
	e := newEnv(t)
	a, b := e.newStore(), e.newStore()
	p := a.product(10000)
	a.stock(p, 20)
	foreignCustomer, foreignSupplier, foreignShift := b.customer(), b.supplier(), b.openShift(b.owner)

	r := e.do("POST", "/purchases", a.owner, map[string]any{"supplier_id": foreignSupplier, "items": []any{map[string]any{"product_unit_id": p.unit, "quantity_milli": 1000, "unit_cost": 5000}}})
	if r.Status < 400 || r.Status >= 500 {
		t.Errorf("pemasok toko lain pada pembelian: %d %s", r.Status, r.Body)
	}
	for name, extra := range map[string]map[string]any{
		"pelanggan toko lain": {"customer_id": foreignCustomer},
		"sif toko lain":       {"shift_id": foreignShift},
	} {
		r = e.do("POST", "/sales", a.owner, a.saleBody(p, 1, 10000, "qris", extra))
		if r.Status < 400 || r.Status >= 500 {
			t.Errorf("%s pada penjualan: %d %s", name, r.Status, r.Body)
		}
	}
	r = e.do("POST", "/sales", a.owner, a.saleBody(p, 1, 10000, "qris", map[string]any{"shift_id": "", "customer_id": ""}))
	status(t, r, http.StatusCreated, "shift_id dan customer_id kosong dianggap tidak ada")

	debt := a.sell(p, 1, 10000, "debt", map[string]any{"customer_id": a.customer()})
	receivable := e.text(`SELECT id::text FROM receivables WHERE sale_id=$1`, debt.id)
	r = e.do("POST", "/receivables/"+receivable+"/payments", a.owner, map[string]any{"amount": 1000, "method": "transfer", "shift_id": foreignShift})
	if r.Status < 400 || r.Status >= 500 {
		t.Errorf("sif toko lain pada pembayaran piutang: %d %s", r.Status, r.Body)
	}

	bought := a.buy(p, 1, 5000, nil)
	payable := e.text(`SELECT id::text FROM payables WHERE purchase_id=$1`, bought.id)
	r = e.do("POST", "/payables/"+payable+"/payments", a.owner, map[string]any{"amount": 1000, "method": "transfer", "shift_id": foreignShift})
	if r.Status < 400 || r.Status >= 500 {
		t.Errorf("sif toko lain pada pembayaran hutang: %d %s", r.Status, r.Body)
	}
	r = e.do("POST", "/purchases/"+bought.id+"/returns", a.owner, map[string]any{"items": []any{map[string]any{"purchase_item_id": bought.item, "quantity_milli": 1000}}, "reason": "uji sif", "settlement": "transfer", "shift_id": foreignShift})
	if r.Status < 400 || r.Status >= 500 {
		t.Errorf("sif toko lain pada retur beli: %d %s", r.Status, r.Body)
	}
	equal(t, e.count(`SELECT count(*) FROM payments WHERE store_id=$1 AND shift_id=$2`, a.id, foreignShift), 0, "pembayaran memakai sif toko lain")
}

func TestT05ExportRequiresFinancialPermission(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	token := e.token(s.user("stock_admin"), "gudang")
	for _, kind := range []string{"payables", "receivables"} {
		status(t, e.do("GET", "/reports/export/"+kind, token, nil), http.StatusForbidden, "stock_admin export "+kind)
		status(t, e.do("GET", "/reports/export/"+kind, s.owner, nil), http.StatusOK, "owner export "+kind)
	}
	status(t, e.do("GET", "/reports/export/products", token, nil), http.StatusOK, "stock_admin export produk")
}
