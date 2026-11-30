package app_test

import (
	"testing"

	"github.com/pos/backend/internal/testkit"
)

// completeVictim menambah dokumen koreksi, sehingga setiap tabel usaha berisi.
func completeVictim(t *testing.T, v victim) {
	t.Helper()
	owner := v.shop.Owner
	must := func(r testkit.Response) testkit.Response {
		t.Helper()
		if r.Status != 201 {
			t.Fatalf("siapkan: %d %s", r.Status, r.Body)
		}
		return r
	}
	must(owner.Post("/api/v1/sales/"+v.sale+"/returns", J{"reason": "x", "expected_total_rp": "777100",
		"items":    []J{{"sale_item_id": v.saleItem, "quantity": "1", "condition": "SELLABLE"}},
		"payments": []J{{"method": "QRIS", "amount_rp": "777100", "external_reference": "x"}}}))
	must(owner.Post("/api/v1/purchases/"+v.purchase+"/corrections", J{"reason": "x", "settlement": "EXTERNAL",
		"items": []J{{"purchase_item_id": v.purchaseItem, "new_cost_rp": "310000", "expected_cost_rp": "300000"}}}))
	must(owner.Post("/api/v1/purchases/"+v.purchase+"/returns", J{"reason": "x", "expected_refund_rp": "155000",
		"items":    []J{{"purchase_item_id": v.purchaseItem, "quantity": "1"}},
		"payments": []J{{"method": "TRANSFER", "amount_rp": "155000", "external_reference": "x"}}}))
}
