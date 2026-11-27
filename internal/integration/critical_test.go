package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestK2RoundingIsBounded(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(5000000)
	s.stock(p, 10)
	for _, c := range []struct{ rounding, want int64 }{
		{-4999999, http.StatusUnprocessableEntity},
		{-1000, http.StatusUnprocessableEntity},
		{1000, http.StatusUnprocessableEntity},
		{-999, http.StatusCreated},
		{999, http.StatusCreated},
	} {
		r := e.do("POST", "/sales", s.owner, s.saleBody(p, 1, 5000000+c.rounding, "qris", map[string]any{"rounding": c.rounding}))
		status(t, r, int(c.want), "rounding "+stringify(c.rounding))
	}
}

// apiBalance membaca saldo seperti yang dilihat klien.
func (s *store) apiBalance(p product) int64 {
	s.t.Helper()
	r := s.must("GET", "/inventory/balances?limit=100", s.owner, nil)
	var out struct {
		Data []struct {
			ProductID     string `json:"product_id"`
			QuantityMilli int64  `json:"quantity_milli"`
		} `json:"data"`
	}
	if err := json.Unmarshal(r.Body, &out); err != nil {
		s.t.Fatal(err)
	}
	for _, v := range out.Data {
		if v.ProductID == p.id {
			return v.QuantityMilli
		}
	}
	s.t.Fatalf("produk tidak ada pada saldo: %s", r.Body)
	return 0
}

func TestK3RepeatedProductInOneTransactionKeepsBalance(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	s.stock(p, 1000)
	line := map[string]any{"product_unit_id": p.unit, "quantity_milli": 1000}
	for i := 1; i <= 8; i++ {
		s.must("POST", "/sales", s.owner, s.saleBody(p, 1, 3000, "qris", map[string]any{"items": []any{line, line, line}}))
		if got, want := s.apiBalance(p), int64(1000000-3000*i); got != want {
			t.Fatalf("penjualan ke-%d: saldo %d, ingin %d", i, got, want)
		}
	}
	// Penerimaan dengan beberapa baris produk yang sama.
	item := map[string]any{"product_unit_id": p.unit, "quantity_milli": 10000, "unit_cost": 100}
	id := s.must("POST", "/purchases", s.owner, map[string]any{"supplier_id": s.supplier(), "items": []any{item, item, item, item}}).Data["id"].(string)
	var receive []any
	rows, err := e.db.Query(context.Background(), `SELECT id::text FROM purchase_items WHERE purchase_id=$1`, id)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var itemID string
		if err = rows.Scan(&itemID); err != nil {
			t.Fatal(err)
		}
		receive = append(receive, map[string]any{"purchase_item_id": itemID, "quantity_milli": 10000})
	}
	rows.Close()
	s.must("POST", "/purchases/"+id+"/receive", s.owner, map[string]any{"items": receive})
	equal(t, s.apiBalance(p), 1000000-24000+40000, "saldo setelah penerimaan")
	equal(t, e.count(`SELECT sum(quantity_milli)::bigint FROM stock_movements WHERE product_id=$1`, p.id), s.apiBalance(p), "saldo = jumlah mutasi")
}

func TestK4ReceiptNumbersDoNotCollideAcrossDevices(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	s.stock(p, 10)
	second := e.token(s.username, "kasir-kedua")
	first, other := s.saleBody(p, 1, 1000, "qris", nil), s.saleBody(p, 1, 1000, "qris", nil)
	other["device_sequence"] = first["device_sequence"]
	a := e.do("POST", "/sales", s.owner, first)
	b := e.do("POST", "/sales", second, other)
	status(t, a, http.StatusCreated, "perangkat pertama")
	status(t, b, http.StatusCreated, "perangkat kedua dengan urutan sama")
	equal(t, e.count(`SELECT count(DISTINCT number) FROM sales WHERE store_id=$1`, s.id), 2, "nomor unik")
}

type operation struct {
	id   string
	seq  int64
	kind string
}

func (s *store) newOp(kind string, payload map[string]any) operation {
	id := uuid.NewString()
	if v, ok := payload["id"].(string); ok {
		id = v
	}
	return operation{id: id, seq: s.seq.Add(1), kind: kind}
}

func (s *store) send(op operation, payload map[string]any) map[string]any {
	s.t.Helper()
	r := s.do("POST", "/sync/push", s.owner, map[string]any{"operations": []any{map[string]any{"id": op.id, "device_sequence": op.seq, "type": op.kind, "payload": payload}}})
	var out struct {
		Data struct {
			Operations []map[string]any `json:"operations"`
		} `json:"data"`
	}
	if err := json.Unmarshal(r.Body, &out); err != nil || len(out.Data.Operations) != 1 {
		s.t.Fatalf("push: %d %s", r.Status, r.Body)
	}
	return out.Data.Operations[0]
}

func TestK5FailedOperationCanBeRetried(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	payload := s.saleBody(p, 1, 1000, "qris", nil)
	op := s.newOp("sale.create", payload)
	equal(t, s.send(op, payload)["error_code"], any("insufficient_stock"), "stok kosong")
	s.stock(p, 5)
	r := s.send(op, payload)
	equal(t, r["status"], any("succeeded"), "kirim ulang setelah stok ada: "+stringify(r))
	r = s.send(op, payload)
	equal(t, r["replayed"], any(true), "replay sukses")
	equal(t, s.balance(p), 4000, "stok terpotong sekali")

	changed := s.saleBody(p, 2, 2000, "qris", nil)
	changed["id"] = payload["id"]
	equal(t, s.send(op, changed)["status"], any("conflict"), "payload beda setelah sukses")

	other := operation{id: op.id, seq: op.seq, kind: "inventory.adjust"}
	equal(t, s.send(other, payload)["status"], any("conflict"), "jenis operasi berbeda")
}

func TestK5InterruptedOperationIsRecovered(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	s.stock(p, 10)
	mark := func(id, state string) {
		if _, err := e.db.Exec(context.Background(), `UPDATE sync_operations SET status=$2,result=NULL WHERE id=$1`, id, state); err != nil {
			t.Fatal(err)
		}
	}
	sale := s.saleBody(p, 1, 1000, "qris", nil)
	saleOp := s.newOp("sale.create", sale)
	adjust := map[string]any{"product_id": p.id, "movement_type": "adjustment", "quantity_milli": -1000, "reason": "rusak sebagian"}
	adjustOp := s.newOp("inventory.adjust", adjust)
	equal(t, s.send(saleOp, sale)["status"], any("succeeded"), "jual")
	equal(t, s.send(adjustOp, adjust)["status"], any("succeeded"), "penyesuaian")

	// Proses mati setelah commit, sebelum status diperbarui.
	for _, state := range []string{"processing", "failed"} {
		mark(saleOp.id, state)
		mark(adjustOp.id, state)
		equal(t, s.send(saleOp, sale)["status"], any("succeeded"), "jual dari "+state)
		r := s.send(adjustOp, adjust)
		equal(t, r["status"], any("succeeded"), "penyesuaian dari "+state+": "+stringify(r))
	}
	equal(t, s.balance(p), 8000, "tidak ada yang diterapkan dua kali")
}

func TestK5OfflineCashSaleAfterShiftClosed(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(10000)
	s.stock(p, 10)
	shift := s.openShift(s.owner)
	soldAt := time.Now().UTC()
	s.closeShift(s.owner, shift) // opening 100000, actual 0

	online := e.do("POST", "/sales", s.owner, s.saleBody(p, 1, 10000, "cash", map[string]any{"shift_id": shift, "business_at": soldAt}))
	status(t, online, http.StatusConflict, "penjualan online ke sif tertutup")

	outside := s.saleBody(p, 1, 10000, "cash", map[string]any{"shift_id": shift, "business_at": soldAt.Add(-2 * time.Hour)})
	outsideOp := s.newOp("sale.create", outside)
	equal(t, s.send(outsideOp, outside)["error_code"], any("shift_required"), "di luar masa sif")

	offline := s.saleBody(p, 1, 10000, "cash", map[string]any{"shift_id": shift, "business_at": soldAt})
	r := s.send(s.newOp("sale.create", offline), offline)
	equal(t, r["status"], any("succeeded"), "terjadi saat sif terbuka: "+stringify(r))
	equal(t, e.count(`SELECT expected_amount FROM cash_shifts WHERE id=$1`, shift), 110000, "kas seharusnya")
	equal(t, e.count(`SELECT difference_amount FROM cash_shifts WHERE id=$1`, shift), -110000, "selisih")

	// Operasi gagal boleh diperbaiki isinya lalu dikirim ulang.
	next := s.openShift(s.owner)
	outside["shift_id"] = next
	outside["business_at"] = time.Now().UTC()
	r = s.send(outsideOp, outside)
	equal(t, r["status"], any("succeeded"), "kirim ulang dengan sif baru: "+stringify(r))
}

func TestK6PullReturnsStringIDsAndPaginates(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	want := map[string]bool{}
	for i := 0; i < 5; i++ {
		want[s.product(1000).id] = false
	}
	cursor := ""
	for page := 0; page < 100; page++ {
		path := "/sync/pull?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		r := e.must("GET", path, s.owner, nil)
		products, _ := r.Data["products"].([]any)
		for _, v := range products {
			row := v.(map[string]any)
			id, ok := row["id"].(string)
			if !ok {
				t.Fatalf("id produk bukan string: %v", row["id"])
			}
			if _, ok = row["base_unit_id"].(string); !ok {
				t.Fatalf("base_unit_id bukan string: %v", row["base_unit_id"])
			}
			want[id] = true
		}
		cursor, _ = r.Data["cursor"].(string)
		if r.Data["has_more"] != true {
			break
		}
	}
	for id, seen := range want {
		if !seen {
			t.Errorf("produk %s tidak tertarik", id)
		}
	}
}
