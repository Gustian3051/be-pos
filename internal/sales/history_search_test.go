package sales_test

import (
	"strings"
	"testing"

	"github.com/pos/backend/internal/testkit"
)

func TestHistorySearch(t *testing.T) {
	shop, coffee := stocked(t)
	// 23:59:59 tanggal 10 dan 00:00 tanggal 11 menurut Asia/Jakarta.
	for _, at := range []string{"2026-01-10T16:59:59Z", "2026-01-10T17:00:00Z"} {
		sale := shop.Sell(line(coffee.PU[0], "1"))
		if sale.Status != 201 {
			t.Fatalf("jual: %d %s", sale.Status, sale.Body)
		}
		if _, err := shop.App.Owner.Exec(t.Context(), `UPDATE sales SET posted_at=$2 WHERE id=$1`, sale.Str("data", "id"), at); err != nil {
			t.Fatal(err)
		}
	}
	numbers := func(query string) string {
		r := shop.Cashier.Do("GET", "/api/v1/sales?"+query, nil)
		if r.Status != 200 {
			t.Fatalf("%s: %d %s", query, r.Status, r.Body)
		}
		var out []string
		for i := range r.Len("data") {
			out = append(out, r.Str("data", i, "number"))
		}
		return strings.Join(out, ",")
	}
	for query, want := range map[string]string{
		"search=000002":                 "SL-000002",
		"search=sl-00000":               "SL-000002,SL-000001",
		"search=%25":                    "",
		"search=_":                      "",
		"from=2026-01-11":               "SL-000002",
		"to=2026-01-10":                 "SL-000001",
		"from=2026-01-10&to=2026-01-10": "SL-000001",
		"search=000001&from=2026-01-11": "",
	} {
		if got := numbers(query); got != want {
			t.Errorf("%s: %q, mau %q", query, got, want)
		}
	}
	for _, query := range []string{"from=kemarin", "to=2026-13-01", "from=2026-01-11&to=2026-01-10",
		"search=" + strings.Repeat("a", 51), "search=%00"} {
		if r := shop.Cashier.Do("GET", "/api/v1/sales?"+query, nil); r.Status != 422 {
			t.Errorf("%s: %d %s", query, r.Status, r.Body)
		}
	}
	first := shop.Cashier.Do("GET", "/api/v1/sales?search=SL&limit=1", nil)
	next := shop.Cashier.Do("GET", "/api/v1/sales?search=SL&limit=1&cursor="+first.Str("meta", "next_cursor"), nil)
	if first.Str("data", 0, "number") != "SL-000002" || next.Str("data", 0, "number") != "SL-000001" || next.Str("meta", "next_cursor") != "" {
		t.Fatalf("halaman: %s | %s", first.Body, next.Body)
	}
	other := testkit.NewShop(shop.App)
	if r := other.Cashier.Do("GET", "/api/v1/sales?search=000001", nil); r.Status != 200 || r.Len("data") != 0 {
		t.Fatalf("kasir lain: %d %s", r.Status, r.Body)
	}
}
