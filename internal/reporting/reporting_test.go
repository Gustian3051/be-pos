package reporting_test

import (
	"encoding/csv"
	"strings"
	"testing"
	"time"

	"github.com/pos/backend/internal/reporting"
	"github.com/pos/backend/internal/testkit"
)

type JSON = testkit.JSON

func TestDayRange(t *testing.T) {
	jakarta, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		t.Fatal(err)
	}
	start, end, err := reporting.DayRange("2026-11-30", "2026-11-30", jakarta)
	if err != nil || start.Format(time.RFC3339) != "2026-11-29T17:00:00Z" || end.Format(time.RFC3339) != "2026-11-30T17:00:00Z" {
		t.Fatalf("%v %v %v", start, end, err)
	}
	if _, _, err := reporting.DayRange("2026-01-01", "2027-01-01", jakarta); err != nil {
		t.Fatalf("366 hari: %v", err)
	}
	for _, c := range [][2]string{{"2026-01-01", "2027-01-02"}, {"2026-02-02", "2026-02-01"}, {"", "2026-02-01"}, {"2026-13-01", "2026-13-02"}, {"01/02/2026", "2026-02-01"}} {
		if _, _, err := reporting.DayRange(c[0], c[1], jakarta); err == nil {
			t.Errorf("%v diterima", c)
		}
	}
}

func TestCSVSafe(t *testing.T) {
	for in, want := range map[string]string{"=1+1": "'=1+1", "+62": "'+62", "-2": "'-2", "@x": "'@x", "\tx": "'\tx", "\rx": "'\rx", "kopi": "kopi", "": ""} {
		if got := reporting.CSVSafe(in); got != want {
			t.Errorf("%q => %q", in, got)
		}
	}
}

// AT-17 dan BR-12: batas hari mengikuti zona toko, total cocok dengan data.
func TestSalesAndProfitReports(t *testing.T) {
	a := testkit.NewApp(t)
	a.Clock.Set(time.Date(2026, 11, 29, 16, 59, 59, 0, time.UTC)) // 29 Nov 23:59:59 WIB
	shop := testkit.NewShop(a)
	coffee := shop.Owner.Coffee()
	shop.Owner.Opening(coffee.ID, coffee.PU[2], "5", "750000")
	if r := shop.Sell(testkit.Line{Unit: coffee.PU[2], Qty: "1"}); r.Status != 201 {
		t.Fatal(r.Body)
	}
	a.Clock.Set(time.Date(2026, 11, 29, 17, 0, 0, 0, time.UTC)) // 30 Nov 00:00 WIB
	body := shop.CheckoutBody(shop.Quote(testkit.Line{Unit: coffee.PU[2], Qty: "1"}))
	body["payments"] = []JSON{{"method": "QRIS", "amount_rp": "165000", "external_reference": "q"}}
	if r := shop.Cashier.Post("/api/v1/sales", body); r.Status != 201 {
		t.Fatal(r.Body)
	}
	owner := a.As("OWNER")

	day := owner.Do("GET", "/api/v1/reports/sales?from=2026-11-30&to=2026-11-30", nil)
	if day.Status != 200 || day.Get("data", "transaction_count") != float64(1) || day.Str("data", "total_rp") != "165000" ||
		day.Str("data", "payment_breakdown", 0, "method") != "QRIS" || day.Str("data", "daily", 0, "date") != "2026-11-30" {
		t.Fatalf("30 Nov: %d %s", day.Status, day.Body)
	}
	both := owner.Do("GET", "/api/v1/reports/sales?from=2026-11-29&to=2026-11-30", nil)
	if both.Get("data", "transaction_count") != float64(2) || both.Str("data", "total_rp") != "330000" || both.Len("data", "daily") != 2 ||
		both.Len("data", "payment_breakdown") != 2 {
		t.Fatalf("dua hari: %s", both.Body)
	}
	profit := owner.Do("GET", "/api/v1/reports/profit?from=2026-11-29&to=2026-11-30", nil)
	if profit.Str("data", "revenue_rp") != "330000" || profit.Str("data", "cogs_rp") != "300000" || profit.Str("data", "gross_profit_rp") != "30000" ||
		profit.Str("data", "daily", 0, "gross_profit_rp") != "15000" {
		t.Fatalf("profit: %s", profit.Body)
	}
	empty := owner.Do("GET", "/api/v1/reports/sales?from=2025-01-01&to=2025-01-31", nil)
	if empty.Status != 200 || empty.Str("data", "total_rp") != "0" || empty.Get("data", "daily") == nil || empty.Len("data", "daily") != 0 {
		t.Fatalf("kosong: %s", empty.Body)
	}
	for _, query := range []string{"", "?from=2026-11-30&to=2026-11-29", "?from=2025-01-01&to=2026-01-02", "?from=2026-11-29&to=2026-11-30&format=xml"} {
		if r := owner.Do("GET", "/api/v1/reports/sales"+query, nil); r.Status != 422 {
			t.Errorf("%q: %d", query, r.Status)
		}
	}

	file := owner.Do("GET", "/api/v1/reports/profit?from=2026-11-29&to=2026-11-30&format=csv", nil)
	rows, err := csv.NewReader(strings.NewReader(file.Body)).ReadAll()
	if file.Status != 200 || err != nil || !strings.HasPrefix(file.Header.Get("Content-Type"), "text/csv") || len(rows) != 3 ||
		strings.Join(rows[0], ",") != "date,revenue_rp,cogs_rp,gross_profit_rp,damaged_loss_rp,purchase_variance_rp,expense_rp,net_after_rp" || rows[2][3] != "15000" {
		t.Fatalf("csv: %d %v %v", file.Status, rows, err)
	}

	// Rugi dilaporkan apa adanya (angka negatif tidak diberi tanda kutip).
	owner.Do("PATCH", "/api/v1/products/"+coffee.ID+"/units/"+coffee.PU[2]+"/price", JSON{"selling_price_rp": "1000", "reason": "obral"}, "If-Match", "1")
	a.Clock.Set(time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC))
	late := testkit.NewShop(a)
	if r := late.Sell(testkit.Line{Unit: coffee.PU[2], Qty: "1"}); r.Status != 201 {
		t.Fatal(r.Body)
	}
	reader := a.As("OWNER")
	loss := reader.Do("GET", "/api/v1/reports/profit?from=2026-12-05&to=2026-12-05", nil)
	if loss.Str("data", "gross_profit_rp") != "-149000" {
		t.Fatalf("rugi: %s", loss.Body)
	}
	lossFile := reader.Do("GET", "/api/v1/reports/profit?from=2026-12-05&to=2026-12-05&format=csv", nil)
	if !strings.Contains(lossFile.Body, ",-149000") {
		t.Fatalf("csv rugi: %s", lossFile.Body)
	}
}

func TestStockAndShiftReports(t *testing.T) {
	a := testkit.NewApp(t)
	shop := testkit.NewShop(a)
	body, units, cat := shop.Owner.ProductSpec("PACKAGED", "GENERAL", "COUNT", []string{"1"}, []string{"100"})
	body["name"], body["minimum_base_qty"] = "=HYPERLINK(1)", "5"
	p := shop.Owner.CreateProduct(body, units, cat)
	shop.Owner.Opening(p.ID, p.PU[0], "3", "300")

	owner := shop.Owner.Do("GET", "/api/v1/reports/stock", nil)
	if owner.Status != 200 || owner.Get("data", 0, "low_stock") != true || owner.Str("data", 0, "value_rp") != "300" || owner.Str("data", 0, "buckets", 0, "quantity") != "3" {
		t.Fatalf("stok: %d %s", owner.Status, owner.Body)
	}
	admin := a.As("ADMIN")
	if r := admin.Do("GET", "/api/v1/reports/stock", nil); r.Status != 200 || r.Get("data", 0, "value_rp") != nil {
		t.Fatalf("admin: %d %s", r.Status, r.Body)
	}
	file := admin.Do("GET", "/api/v1/reports/stock?format=csv", nil)
	if file.Status != 200 || !strings.Contains(file.Body, "'=HYPERLINK(1)") || strings.Contains(file.Body, "value_rp") {
		t.Fatalf("csv admin: %s", file.Body)
	}
	if r := shop.Owner.Do("GET", "/api/v1/reports/stock?format=csv", nil); !strings.Contains(r.Body, "value_rp") {
		t.Fatalf("csv owner: %s", r.Body)
	}
	if r := shop.Owner.Do("GET", "/api/v1/reports/stock?from=2026-01-01&to=2026-01-02", nil); r.Status != 422 {
		t.Fatalf("stok historis: %d", r.Status)
	}

	shop.Cashier.CloseShift(shop.Shift, "199000", "=kurang")
	shifts := shop.Owner.Do("GET", "/api/v1/reports/shifts", nil)
	if shifts.Status != 200 || shifts.Str("data", 0, "variance_rp") != "-1000" || shifts.Str("data", 0, "expected_cash_rp") != "200000" ||
		shifts.Str("data", 0, "status") != "CLOSED" || shifts.Str("data", 0, "cashier_name") == "" {
		t.Fatalf("shift: %d %s", shifts.Status, shifts.Body)
	}
	shiftFile := shop.Owner.Do("GET", "/api/v1/reports/shifts?format=csv", nil)
	if !strings.Contains(shiftFile.Body, "'=kurang") || !strings.Contains(shiftFile.Body, ",-1000,") {
		t.Fatalf("csv shift: %s", shiftFile.Body)
	}
}

func TestReportPermissionsAndAuditLog(t *testing.T) {
	a := testkit.NewApp(t)
	owner, admin, kasir := a.As("OWNER"), a.As("ADMIN"), a.As("CASHIER")
	period := "?from=2026-01-01&to=2026-01-02"
	paths := map[string][2]int{ // status ADMIN, CASHIER
		"/api/v1/reports/sales" + period:  {403, 403},
		"/api/v1/reports/profit" + period: {403, 403},
		"/api/v1/reports/stock":           {200, 403},
		"/api/v1/reports/shifts":          {403, 403},
		"/api/v1/audit-logs":              {403, 403},
	}
	for path, want := range paths {
		for i, c := range []*testkit.Client{admin, kasir} {
			if r := c.Do("GET", path, nil); r.Status != want[i] {
				t.Errorf("%s peran %d: %d", path, i, r.Status)
			}
		}
		if r := owner.Do("GET", path, nil); r.Status != 200 {
			t.Errorf("%s owner: %d %s", path, r.Status, r.Body)
		}
	}
	category := admin.Category("GENERAL")
	logs := owner.Do("GET", "/api/v1/audit-logs?entity_type=category&entity_id="+category, nil)
	if logs.Len("data") != 1 || logs.Str("data", 0, "action") != "category.create" || logs.Str("data", 0, "actor_id") != admin.UserID.String() ||
		logs.Str("data", 0, "request_id") == "" || strings.Contains(logs.Body, "after") || strings.Contains(logs.Body, "before") {
		t.Fatalf("audit: %s", logs.Body)
	}
	first := owner.Do("GET", "/api/v1/audit-logs?limit=2", nil)
	second := owner.Do("GET", "/api/v1/audit-logs?limit=2&cursor="+first.Str("meta", "next_cursor"), nil)
	if first.Len("data") != 2 || second.Status != 200 || second.Str("data", 0, "id") == first.Str("data", 1, "id") {
		t.Fatalf("cursor: %s | %s", first.Body, second.Body)
	}
}
