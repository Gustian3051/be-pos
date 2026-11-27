package integration

import (
	"context"
	"encoding/base64"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func (e *env) exec(query string, args ...any) {
	e.t.Helper()
	if _, err := e.db.Exec(context.Background(), query, args...); err != nil {
		e.t.Fatalf("exec %q: %v", query, err)
	}
}

func rejected(t *testing.T, r response, context string) {
	t.Helper()
	if r.Status < 400 || r.Status >= 500 {
		t.Errorf("%s: harus ditolak 4xx, dapat %d %s", context, r.Status, r.Body)
	}
}

func TestS08PaymentOverflowRejected(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	s.stock(p, 10)
	body := s.saleBody(p, 1, 1000, "qris", map[string]any{"payments": []any{
		map[string]any{"method": "qris", "amount": int64(math.MaxInt64)},
		map[string]any{"method": "qris", "amount": int64(math.MaxInt64)},
		map[string]any{"method": "qris", "amount": 1002},
	}})
	rejected(t, e.do("POST", "/sales", s.owner, body), "jumlah pembayaran melimpah")
}

func TestS09S10PartialReturnsSumToTotal(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(3333)
	s.stock(p, 100)
	v := s.sell(p, 3, 10000, "qris", map[string]any{"rounding": 1})
	var sum int64
	for i := 0; i < 3; i++ {
		r := s.returnSale(v, 1000, "qris", nil)
		status(t, r, http.StatusCreated, "retur satuan")
		sum += num(r.Data["total"])
		if i == 0 {
			rejected(t, s.returnSale(v, math.MaxInt64, "qris", nil), "qty retur melimpah")
		}
	}
	equal(t, sum, 10000, "jumlah retur sebagian")
}

func TestS11VoidItemAmountsMatchTotal(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(10000)
	s.stock(p, 100)
	line := map[string]any{"product_unit_id": p.unit, "quantity_milli": 1000}
	v := s.sell(p, 1, 27000, "qris", map[string]any{"items": []any{line, line, line}, "transaction_discount": 3000})
	status(t, s.void(v.id), http.StatusCreated, "void")
	equal(t, e.count(`SELECT sum(ri.amount)::bigint FROM return_items ri JOIN return_transactions rt ON rt.id=ri.return_id WHERE rt.source_id=$1`, v.id), 27000, "jumlah item")
}

func (s *store) addBatch(p product, qty int64, batch string, expires time.Time) {
	s.t.Helper()
	s.must("POST", "/inventory/adjustments", s.owner, map[string]any{"id": uuid.NewString(), "product_id": p.id, "movement_type": "adjustment", "quantity_milli": qty * 1000, "reason": "stok batch", "batch_number": batch, "expires_on": expires})
}

func (s *store) batchQty(p product, batch string) int64 {
	s.t.Helper()
	return s.count(`SELECT COALESCE(sum(quantity_milli),0)::bigint FROM stock_batches WHERE product_id=$1 AND batch_number=$2`, p.id, batch)
}

func TestS12ReturnGoesBackToOriginalBatch(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000, map[string]any{"track_batch": true})
	next := time.Now().AddDate(0, 1, 0)
	s.addBatch(p, 2, "DEKAT", next)
	s.addBatch(p, 10, "JAUH", next.AddDate(1, 0, 0))
	v := s.sell(p, 5, 5000, "qris", nil)
	status(t, s.returnSale(v, 4000, "qris", nil), http.StatusCreated, "retur 4")
	equal(t, s.batchQty(p, "DEKAT")+s.batchQty(p, "JAUH"), 11000, "total batch")
	equal(t, e.count(`SELECT count(*) FROM stock_batches WHERE product_id=$1`, p.id), 2, "tanpa batch RETURN")
	status(t, s.returnSale(v, 1000, "qris", nil), http.StatusCreated, "retur sisa")
	equal(t, s.batchQty(p, "DEKAT"), 2000, "batch dekat pulih")
	equal(t, s.batchQty(p, "JAUH"), 10000, "batch jauh pulih")

	voided := s.sell(p, 3, 3000, "qris", nil)
	status(t, s.void(voided.id), http.StatusCreated, "void")
	equal(t, s.batchQty(p, "DEKAT"), 2000, "void mengembalikan batch asal")
}

func TestS13ExpiredBatchesAreNotSold(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000, map[string]any{"track_batch": true})
	s.addBatch(p, 5, "BASI", time.Now().AddDate(0, 0, -3))
	r := e.do("POST", "/sales", s.owner, s.saleBody(p, 1, 1000, "qris", nil))
	status(t, r, http.StatusConflict, "hanya batch kedaluwarsa")
	equal(t, r.Code, "batch_expired", "kode")
	s.addBatch(p, 2, "BAIK", time.Now().AddDate(0, 1, 0))
	s.sell(p, 2, 2000, "qris", nil)
	equal(t, s.batchQty(p, "BASI"), 5000, "batch kedaluwarsa utuh")
	equal(t, s.batchQty(p, "BAIK"), 0, "batch baik terpakai")

	// allow_negative_stock berlaku juga untuk produk ber-batch tanpa sisa basi.
	e.exec(`UPDATE stores SET allow_negative_stock=true WHERE id=$1`, s.id)
	minus := s.product(1000, map[string]any{"track_batch": true})
	s.addBatch(minus, 1, "X", time.Now().AddDate(0, 1, 0))
	s.sell(minus, 3, 3000, "qris", nil)
	equal(t, s.balance(minus), -2000, "stok minus diizinkan")
	status(t, e.do("POST", "/sales", s.owner, s.saleBody(p, 1, 1000, "qris", nil)), http.StatusConflict, "basi tetap diblokir walau stok boleh minus")
}

func TestS14S15CashInputsAreStrict(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	rejected(t, e.do("POST", "/shifts", s.owner, map[string]any{}), "buka sif tanpa nominal")
	shift := s.openShift(s.owner)
	rejected(t, e.do("POST", "/shifts/"+shift+"/close", s.owner, map[string]any{}), "tutup sif tanpa nominal")
	equal(t, e.text(`SELECT status FROM cash_shifts WHERE id=$1`, shift), "open", "sif tetap terbuka")
	movement := func(kind, direction string) response {
		return e.do("POST", "/cash-movements", s.owner, map[string]any{"shift_id": shift, "movement_type": kind, "direction": direction, "amount": 1000, "category": "uji", "notes": "uji arah"})
	}
	rejected(t, movement("expense", "in"), "pengeluaran masuk")
	rejected(t, movement("income", "out"), "pemasukan keluar")
	rejected(t, movement("owner_draw", "in"), "prive masuk")
	status(t, movement("expense", "out"), http.StatusCreated, "pengeluaran sah")
	status(t, movement("correction", "in"), http.StatusCreated, "koreksi dua arah")
}

func TestS16IdempotencyKeyPreventsDoubleRecording(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	shift := s.openShift(s.owner)
	body := map[string]any{"shift_id": shift, "movement_type": "expense", "direction": "out", "amount": 1000, "category": "uji", "notes": "sekali saja"}
	key := uuid.NewString()
	first := e.do("POST", "/cash-movements", s.owner, body, "Idempotency-Key", key)
	second := e.do("POST", "/cash-movements", s.owner, body, "Idempotency-Key", key)
	status(t, first, http.StatusCreated, "pertama")
	status(t, second, http.StatusCreated, "ulang")
	equal(t, string(second.Body), string(first.Body), "respons sama")
	equal(t, e.count(`SELECT count(*) FROM cash_movements WHERE store_id=$1`, s.id), 1, "satu mutasi")
	changed := map[string]any{"shift_id": shift, "movement_type": "expense", "direction": "out", "amount": 2000, "category": "uji", "notes": "beda"}
	status(t, e.do("POST", "/cash-movements", s.owner, changed, "Idempotency-Key", key), http.StatusConflict, "kunci dipakai isi lain")

	// Permintaan gagal tidak mengunci kuncinya.
	retry := uuid.NewString()
	rejected(t, e.do("POST", "/cash-movements", s.owner, map[string]any{"movement_type": "expense", "direction": "out", "amount": 1000, "category": "uji", "notes": "tanpa sif"}, "Idempotency-Key", retry), "gagal")
	status(t, e.do("POST", "/cash-movements", s.owner, body, "Idempotency-Key", retry), http.StatusCreated, "kirim ulang setelah gagal")

	// Berlaku juga untuk cicilan piutang dan pembuatan pembelian.
	p := s.product(100000)
	s.stock(p, 10)
	v := s.sell(p, 1, 100000, "debt", map[string]any{"customer_id": s.customer()})
	receivable := e.text(`SELECT id::text FROM receivables WHERE sale_id=$1`, v.id)
	pay := uuid.NewString()
	for i := 0; i < 2; i++ {
		status(t, e.do("POST", "/receivables/"+receivable+"/payments", s.owner, map[string]any{"amount": 1000, "method": "transfer"}, "Idempotency-Key", pay), http.StatusCreated, "cicilan")
	}
	equal(t, e.count(`SELECT paid_amount FROM receivables WHERE id=$1`, receivable), 1000, "cicilan sekali")
	order := map[string]any{"supplier_id": s.supplier(), "items": []any{map[string]any{"product_unit_id": p.unit, "quantity_milli": 1000, "unit_cost": 10}}}
	po := uuid.NewString()
	for i := 0; i < 2; i++ {
		status(t, e.do("POST", "/purchases", s.owner, order, "Idempotency-Key", po), http.StatusCreated, "pembelian")
	}
	equal(t, e.count(`SELECT count(*) FROM purchases WHERE store_id=$1`, s.id), 1, "satu pembelian")
}

func TestS17BusinessTimeIsBounded(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	s.stock(p, 10)
	at := func(d time.Duration) map[string]any {
		return s.saleBody(p, 1, 1000, "qris", map[string]any{"business_at": time.Now().Add(d)})
	}
	rejected(t, e.do("POST", "/sales", s.owner, at(48*time.Hour)), "masa depan")
	rejected(t, e.do("POST", "/sales", s.owner, at(-100*time.Hour)), "terlalu lampau (online)")
	status(t, e.do("POST", "/sales", s.owner, at(-24*time.Hour)), http.StatusCreated, "kemarin")
	late := at(-10 * 24 * time.Hour)
	equal(t, s.push("sale.create", late)["status"], any("succeeded"), "offline 10 hari")
	equal(t, s.push("sale.create", at(-40*24*time.Hour))["status"], any("failed"), "offline 40 hari")
}

func TestS18PullRespectsPermissions(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	e.exec(`UPDATE product_units SET purchase_price=700 WHERE id=$1`, p.unit)
	s.customer()
	cashier := e.token(s.user("cashier"), "kasir-pull")
	warehouse := e.token(s.user("stock_admin"), "gudang-pull")
	price := func(token string) int64 {
		r := e.must("GET", "/sync/pull", token, nil)
		return num(r.Data["product_units"].([]any)[0].(map[string]any)["purchase_price"])
	}
	equal(t, price(s.owner), 700, "owner")
	equal(t, price(cashier), 0, "kasir tidak melihat harga beli")
	customers := func(token string) int {
		list, _ := e.must("GET", "/sync/pull", token, nil).Data["customers"].([]any)
		return len(list)
	}
	equal(t, customers(cashier), 1, "kasir melihat pelanggan")
	equal(t, customers(warehouse), 0, "gudang tidak melihat pelanggan")
}

func TestS19S20PullReportsDeletionsAndOverlaps(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	category := e.must("POST", "/categories", s.owner, map[string]any{"name": "Akan dihapus " + short()}).Data["id"].(string)
	cursor := e.must("GET", "/sync/pull", s.owner, nil).Data["cursor"].(string)
	at, err := time.Parse(time.RFC3339Nano, cursor)
	if err != nil {
		t.Fatalf("kursor %q: %v", cursor, err)
	}
	if time.Since(at) < 30*time.Second {
		t.Errorf("kursor tanpa tumpang tindih: %s", cursor)
	}
	e.must("DELETE", "/categories/"+category, s.owner, nil)
	r := e.must("GET", "/sync/pull?cursor="+cursor, s.owner, nil)
	if !strings.Contains(string(r.Body), category) || !strings.Contains(string(r.Body), `"deleted"`) {
		t.Fatalf("penghapusan tidak dikirim: %s", r.Body)
	}
}

func TestS21ReplayMustMatchOriginal(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	s.stock(p, 10)
	body := s.saleBody(p, 1, 1000, "qris", nil)
	e.must("POST", "/sales", s.owner, body)
	status(t, e.do("POST", "/sales", s.owner, body), http.StatusCreated, "ulang identik")
	equal(t, e.count(`SELECT count(*) FROM audit_logs WHERE store_id=$1 AND action='sale.create'`, s.id), 1, "audit sekali")
	changed := s.saleBody(p, 2, 2000, "qris", nil)
	changed["id"] = body["id"]
	r := e.do("POST", "/sales", s.owner, changed)
	status(t, r, http.StatusConflict, "ID sama isi beda")
	equal(t, r.Code, "sale_id_conflict", "kode")
}

func TestReviewClosedShiftWindowAndAudit(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(10000)
	s.stock(p, 10)
	old := s.openShift(s.owner)
	s.closeShift(s.owner, old)
	e.exec(`UPDATE cash_shifts SET opened_at=now()-interval '10 days',closed_at=now()-interval '9 days' WHERE id=$1`, old)
	body := s.saleBody(p, 1, 10000, "cash", map[string]any{"shift_id": old, "business_at": time.Now().Add(-9*24*time.Hour - time.Hour)})
	equal(t, s.push("sale.create", body)["error_code"], any("shift_required"), "sif terlalu lama ditutup")

	recent := s.openShift(s.owner)
	soldAt := time.Now()
	s.closeShift(s.owner, recent)
	ok := s.saleBody(p, 1, 10000, "cash", map[string]any{"shift_id": recent, "business_at": soldAt})
	equal(t, s.push("sale.create", ok)["status"], any("succeeded"), "sif baru ditutup")
	equal(t, e.count(`SELECT count(*) FROM audit_logs WHERE store_id=$1 AND action='shift.recalculated' AND object_id=$2`, s.id, recent), 1, "jejak hitung ulang")
}

func TestReviewBrokenCursorAndUppercaseIDs(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	s.stock(p, 10)
	broken := "v1." + base64.RawURLEncoding.EncodeToString([]byte(`{"watermark":"2026-01-01T00:00:00Z","products":{"time":"2026-01-01T00:00:00Z","id":"[18 52]"}}`))
	r := e.do("GET", "/sync/pull?cursor="+broken, s.owner, nil)
	status(t, r, http.StatusUnprocessableEntity, "kursor lama yang rusak")
	equal(t, r.Code, "invalid_cursor", "kode")

	body := s.saleBody(p, 1, 1000, "qris", nil)
	body["id"] = strings.ToUpper(body["id"].(string))
	body["items"] = []any{map[string]any{"product_unit_id": strings.ToUpper(p.unit), "quantity_milli": 1000}}
	res := s.send(operation{id: uuid.NewString(), seq: s.seq.Add(1), kind: "sale.create"}, body)
	equal(t, res["status"], any("succeeded"), "UUID huruf besar: "+stringify(res))
}
