package cashier_test

import (
	"strings"
	"testing"

	"github.com/pos/backend/internal/testkit"
)

func TestOpenShiftList(t *testing.T) {
	a := testkit.NewApp(t)
	shop := testkit.NewShop(a)
	list := shop.Owner.Do("GET", "/api/v1/cashier/sessions/open", nil)
	if list.Status != 200 || list.Len("data") != 1 || list.Str("data", 0, "id") != shop.Shift ||
		list.Str("data", 0, "register_code") == "" || list.Str("data", 0, "cashier_name") == "" || strings.Contains(list.Body, "cash_rp") {
		t.Fatalf("owner: %d %s", list.Status, list.Body)
	}
	if r := shop.Cashier.Do("GET", "/api/v1/cashier/sessions/open", nil); r.Status != 403 {
		t.Fatalf("kasir: %d", r.Status)
	}
	for _, role := range []string{"RETUR", "KAS", "KOREKSI"} {
		if r := a.As(role).Do("GET", "/api/v1/cashier/sessions/open", nil); r.Status != 200 || r.Len("data") != 1 {
			t.Fatalf("%s: %d %s", role, r.Status, r.Body)
		}
	}
	shop.Cashier.CloseShift(shop.Shift, "200000", "")
	if r := shop.Owner.Do("GET", "/api/v1/cashier/sessions/open", nil); r.Len("data") != 0 {
		t.Fatalf("setelah tutup: %s", r.Body)
	}
}
