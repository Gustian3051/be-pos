package cashier_test

import (
	"testing"

	"github.com/pos/backend/internal/testkit"
)

// Modal absurd dulu diterima lalu membuat shift tidak bisa ditutup.
func TestAbsurdCashIsRejected(t *testing.T) {
	a := testkit.NewApp(t)
	owner, kasir := a.As("OWNER"), a.As("CASHIER")
	register := owner.Register()
	r := kasir.Post("/api/v1/cashier/sessions", JSON{"register_id": register, "opening_cash_rp": "9223372036854775807"})
	if r.Status != 422 {
		t.Fatalf("modal: %d %s", r.Status, r.Body)
	}
	session := kasir.OpenShift(register, "10000000000000")
	record(t, a, session, kasir.UserID, "IN", 207000)
	if got := kasir.Do("GET", "/api/v1/cashier/sessions/current", nil); got.Status != 200 {
		t.Fatalf("current: %d %s", got.Status, got.Body)
	}
	if x := kasir.CloseShift(session, "9223372036854775807", "x"); x.Status != 422 {
		t.Fatalf("kas aktual: %d %s", x.Status, x.Body)
	}
}
