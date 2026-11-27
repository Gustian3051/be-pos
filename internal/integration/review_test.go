package integration

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/google/uuid"
)

// parallel menjalankan semua permintaan bersamaan.
func parallel(requests []func() response) []response {
	results := make([]response, len(requests))
	var wg sync.WaitGroup
	for i, request := range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = request()
		}()
	}
	wg.Wait()
	return results
}

func TestT17ConcurrentBatchSalesAndPurchaseReturns(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000, map[string]any{"track_batch": true})
	bought := s.buy(p, 500, 100, map[string]any{
		"items":       []any{map[string]any{"product_unit_id": p.unit, "quantity_milli": 500000, "unit_cost": 100, "batch_number": "B-1"}},
		"paid_amount": 50000, "payment_method": "transfer",
	})
	for round := 0; round < 15; round++ {
		var requests []func() response
		for i := 0; i < 3; i++ {
			body := s.saleBody(p, 1, 1000, "qris", nil)
			requests = append(requests, func() response { return e.do("POST", "/sales", s.owner, body) })
		}
		requests = append(requests, func() response { return s.returnPurchase(bought, 1000, "transfer", nil) })
		requests = append(requests, func() response {
			return e.do("POST", "/inventory/adjustments", s.owner, map[string]any{"id": uuid.NewString(), "product_id": p.id, "movement_type": "adjustment", "quantity_milli": 1000, "reason": "uji paralel", "batch_number": "B-1"})
		})
		for i, r := range parallel(requests) {
			if r.Status != http.StatusCreated {
				t.Fatalf("ronde %d permintaan %d: %d %s", round, i, r.Status, r.Body)
			}
		}
	}
	// 500 - 45 jual - 15 retur + 15 penyesuaian
	equal(t, e.count(`SELECT sum(quantity_milli)::bigint FROM stock_batches WHERE product_id=$1`, p.id), 455000, "stok batch")
}

func TestT03DeviceListReturnsUsableIDs(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	r := e.must("GET", "/sync/devices", s.owner, nil)
	var out struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(r.Body, &out); err != nil || len(out.Data) == 0 {
		t.Fatalf("daftar perangkat: %s", r.Body)
	}
	if _, ok := out.Data[0]["id"].(string); !ok {
		t.Fatalf("id perangkat bukan string, tidak bisa dipakai untuk approve: %s", r.Body)
	}
}

func TestReturnResponseStatesMoneyToHandOver(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(100000)
	s.stock(p, 10)
	shift := s.openShift(s.owner)
	v := s.sell(p, 1, 100000, "debt", map[string]any{"customer_id": s.customer()})
	receivable := e.text(`SELECT id::text FROM receivables WHERE sale_id=$1`, v.id)
	e.must("POST", "/receivables/"+receivable+"/payments", s.owner, map[string]any{"amount": 30000, "method": "transfer"})

	id := map[string]any{"id": uuid.NewString(), "shift_id": shift}
	for _, attempt := range []string{"pertama", "ulang"} {
		r := s.returnSale(v, 1000, "cash", id)
		status(t, r, http.StatusCreated, attempt)
		equal(t, num(r.Data["refund_amount"]), 30000, "refund_amount "+attempt)
		equal(t, num(r.Data["debt_reduction"]), 70000, "debt_reduction "+attempt)
	}

	bought := s.buy(p, 10, 10000, map[string]any{"paid_amount": 40000, "payment_method": "transfer"})
	r := s.returnPurchase(bought, 8000, "transfer", nil)
	status(t, r, http.StatusCreated, "retur beli")
	equal(t, num(r.Data["refund_amount"]), 20000, "refund_amount beli")
	equal(t, num(r.Data["debt_reduction"]), 60000, "debt_reduction beli")
}

func TestT16OverlappingOpnamesAreNotAppliedTwice(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	p := s.product(1000)
	s.stock(p, 100)
	items := map[string]any{"items": []any{map[string]any{"product_id": p.id, "physical_quantity_milli": 90000}}}
	first := e.must("POST", "/inventory/opnames", s.owner, items).Data["id"].(string)
	second := e.must("POST", "/inventory/opnames", s.owner, items).Data["id"].(string)
	e.must("POST", "/inventory/opnames/"+first+"/confirm", s.owner, nil)
	r := e.do("POST", "/inventory/opnames/"+second+"/confirm", s.owner, nil)
	status(t, r, http.StatusConflict, "draft tumpang tindih")
	equal(t, r.Code, "opname_outdated", "kode")
	equal(t, s.balance(p), 90000, "stok")

	e.must("PUT", "/inventory/opnames/"+second+"/items", s.owner, items)
	e.must("POST", "/inventory/opnames/"+second+"/confirm", s.owner, nil)
	equal(t, s.balance(p), 90000, "stok setelah hitung ulang")
}
