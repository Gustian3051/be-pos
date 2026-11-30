package reporting_test

import (
	"encoding/csv"
	"strings"
	"testing"
	"time"

	"github.com/pos/backend/internal/testkit"
)

// Penjualan 1 Maret; retur, selisih pembelian dan biaya 2 Maret.
func TestReportsIncludeCorrections(t *testing.T) {
	a := testkit.NewApp(t)
	a.Clock.Set(time.Date(2026, 3, 2, 3, 0, 0, 0, time.UTC))
	shop := testkit.NewShop(a)
	owner := shop.Owner
	coffee := owner.Coffee()
	owner.Opening(coffee.ID, coffee.PU[2], "5", "750000")
	sale := shop.Sell(testkit.Line{Unit: coffee.PU[0], Qty: "3"}, testkit.Line{Unit: coffee.PU[1], Qty: "2"}, testkit.Line{Unit: coffee.PU[2], Qty: "1"})
	if sale.Status != 201 {
		t.Fatal(sale.Body)
	}
	saleID := sale.Str("data", "id")
	if _, err := a.Owner.Exec(t.Context(), `UPDATE sales SET posted_at='2026-03-01T03:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	must := func(r testkit.Response) testkit.Response {
		t.Helper()
		if r.Status != 201 {
			t.Fatalf("%d %s", r.Status, r.Body)
		}
		return r
	}

	detail := owner.Do("GET", "/api/v1/sales/"+saleID, nil)
	must(owner.Post("/api/v1/sales/"+saleID+"/returns", JSON{"reason": "retur", "expected_total_rp": "20000", "cashier_session_id": shop.Shift,
		"payments": []JSON{{"method": "CASH", "amount_rp": "20000"}},
		"items": []JSON{{"sale_item_id": detail.Str("data", "items", 1, "id"), "quantity": "1", "condition": "SELLABLE"},
			{"sale_item_id": detail.Str("data", "items", 0, "id"), "quantity": "1", "condition": "DAMAGED"}}}))

	entry := func(kind, amount string) testkit.Response {
		return must(owner.Post("/api/v1/cash-entries", JSON{"cashier_session_id": shop.Shift, "kind": kind, "amount_rp": amount, "note": "uji"}))
	}
	entry("EXPENSE", "20000")
	wrong := entry("EXPENSE", "7000")
	entry("BANK_DEPOSIT", "30000")
	must(owner.Post("/api/v1/cash-entries/"+wrong.Str("data", "id")+"/reverse", JSON{"note": "salah"}))

	// Retur supplier: dibeli 100000, rata-rata 150000 saat keluar (-50000).
	supplier := owner.Supplier()
	buy := func(p testkit.Product, cost string) testkit.Response {
		return must(owner.Post("/api/v1/purchases", JSON{"supplier_id": supplier,
			"items":    []JSON{{"product_unit_id": p.PU[2], "quantity": "1", "acquisition_cost_rp": cost, "expected_inventory_version": owner.InventoryVersion(p.ID)}},
			"payments": []JSON{{"method": "TRANSFER", "amount_rp": cost, "external_reference": "t"}}}))
	}
	other := owner.Coffee()
	first := buy(other, "100000")
	buy(other, "200000")
	must(owner.Post("/api/v1/purchases/"+first.Str("data", "id")+"/returns", JSON{"reason": "rusak", "expected_refund_rp": "100000",
		"items":    []JSON{{"purchase_item_id": first.Str("data", "items", 0, "id"), "quantity": "1"}},
		"payments": []JSON{{"method": "TRANSFER", "amount_rp": "100000", "external_reference": "r"}}}))
	// Koreksi saat stok habis: seluruhnya selisih (-30000).
	third := owner.Coffee()
	bought := buy(third, "100000")
	must(owner.Post("/api/v1/inventory/adjustments", JSON{"reason": "uji", "items": []JSON{{"product_unit_id": third.PU[2], "direction": "OUT",
		"quantity": "1", "expected_inventory_version": owner.InventoryVersion(third.ID)}}}))
	must(owner.Post("/api/v1/purchases/"+bought.Str("data", "id")+"/corrections", JSON{"reason": "salah", "settlement": "EXTERNAL",
		"items": []JSON{{"purchase_item_id": bought.Str("data", "items", 0, "id"), "new_cost_rp": "130000", "expected_cost_rp": "100000"}}}))

	check := func(r testkit.Response, want map[string]string, path ...any) {
		t.Helper()
		for field, value := range want {
			if got := r.Str(append(append([]any{"data"}, path...), field)...); got != value {
				t.Errorf("%s = %q, mau %q (%s)", field, got, value, r.Body)
			}
		}
	}
	both := "from=2026-03-01&to=2026-03-02"
	profit := owner.Do("GET", "/api/v1/reports/profit?"+both, nil)
	check(profit, map[string]string{"revenue_rp": "187000", "cogs_rp": "168000", "gross_profit_rp": "19000", "damaged_loss_rp": "1500",
		"purchase_variance_rp": "-80000", "expense_rp": "20000", "net_after_rp": "-82500"})
	check(profit, map[string]string{"date": "2026-03-01", "revenue_rp": "207000", "gross_profit_rp": "22500", "net_after_rp": "22500"}, "daily", 0)
	check(profit, map[string]string{"date": "2026-03-02", "revenue_rp": "-20000", "cogs_rp": "-16500", "gross_profit_rp": "-3500", "net_after_rp": "-105000"}, "daily", 1)

	sales := owner.Do("GET", "/api/v1/reports/sales?"+both, nil)
	check(sales, map[string]string{"gross_rp": "207000", "return_rp": "20000", "total_rp": "187000"})
	check(sales, map[string]string{"method": "CASH", "amount_rp": "187000"}, "payment_breakdown", 0)
	if sales.Get("data", "transaction_count") != float64(1) || sales.Len("data", "daily") != 2 {
		t.Errorf("hitungan: %s", sales.Body)
	}

	for report, header := range map[string]string{
		"sales":  "date,transaction_count,total_rp,gross_rp,return_rp",
		"profit": "date,revenue_rp,cogs_rp,gross_profit_rp,damaged_loss_rp,purchase_variance_rp,expense_rp,net_after_rp",
	} {
		file := owner.Do("GET", "/api/v1/reports/"+report+"?"+both+"&format=csv", nil)
		rows, err := csv.NewReader(strings.NewReader(file.Body)).ReadAll()
		if err != nil || len(rows) != 3 || strings.Join(rows[0], ",") != header {
			t.Errorf("csv %s: %v %v", report, rows, err)
		}
	}
}
