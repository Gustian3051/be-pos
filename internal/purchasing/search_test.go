package purchasing_test

import (
	"strings"
	"testing"

	"github.com/pos/backend/internal/testkit"
)

func TestPurchaseSearch(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	coffee := owner.Coffee()
	supplier := owner.Supplier()
	post := func(invoice, version string) string {
		r := owner.Post("/api/v1/purchases", JSON{"supplier_id": supplier, "supplier_invoice": invoice,
			"items": []JSON{line(coffee.PU[2], "1", "150000", version)}, "payments": transfer("150000")})
		if r.Status != 201 {
			t.Fatalf("beli: %d %s", r.Status, r.Body)
		}
		return r.Str("data", "id")
	}
	old := post("FAK-77A", "1")
	post("NOTA_9", "2")
	if _, err := a.Owner.Exec(t.Context(), `UPDATE purchases SET posted_at='2026-01-10T03:00:00Z' WHERE id=$1`, old); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{
		"search=fak-77":   "PU-000001",
		"search=000002":   "PU-000002",
		"search=_9":       "PU-000002",
		"search=%25":      "",
		"to=2026-01-10":   "PU-000001",
		"from=2026-01-11": "PU-000002",
		"supplier_id=" + supplier + "&search=FAK": "PU-000001",
	} {
		r := owner.Do("GET", "/api/v1/purchases?"+query, nil)
		var got []string
		for i := range r.Len("data") {
			got = append(got, r.Str("data", i, "number"))
		}
		if r.Status != 200 || strings.Join(got, ",") != want {
			t.Errorf("%s: %d %v, mau %q", query, r.Status, got, want)
		}
	}
	if r := owner.Do("GET", "/api/v1/purchases?from=x", nil); r.Status != 422 {
		t.Errorf("tanggal salah: %d", r.Status)
	}
}
