package cashier_test

import (
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/cashier"
	"github.com/pos/backend/internal/testkit"
)

type JSON = testkit.JSON

func record(t *testing.T, a *testkit.App, session string, actor uuid.UUID, direction string, amount int64) {
	t.Helper()
	err := pgx.BeginFunc(t.Context(), a.Pool, func(tx pgx.Tx) error {
		return cashier.Record(t.Context(), tx, cashier.Movement{SessionID: uuid.MustParse(session), SourceID: uuid.New(),
			ActorID: actor, Direction: direction, SourceType: "SALE_PAYMENT", Amount: moneyOf(amount)})
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOpenOnlyOnePerRegisterAndUser(t *testing.T) {
	a := testkit.NewApp(t)
	owner, first, second := a.As("OWNER"), a.As("CASHIER"), a.As("CASHIER")
	register := owner.Register()
	if r := a.As("ADMIN").Post("/api/v1/cashier/sessions", JSON{"register_id": register, "opening_cash_rp": "0"}); r.Status != 403 {
		t.Fatalf("admin: %d", r.Status)
	}
	if r := first.Do("GET", "/api/v1/cashier/sessions/current", nil); r.Status != 200 || r.Get("data") != nil {
		t.Fatalf("current kosong: %s", r.Body)
	}
	var wg sync.WaitGroup
	results := make([]testkit.Response, 2)
	for i, c := range []*testkit.Client{first, second} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = c.Post("/api/v1/cashier/sessions", JSON{"register_id": register, "opening_cash_rp": "200000"})
		}()
	}
	wg.Wait()
	if results[0].Status+results[1].Status != 201+409 {
		t.Fatalf("%d %s | %d %s", results[0].Status, results[0].Body, results[1].Status, results[1].Body)
	}
	winner := first
	for i, c := range []*testkit.Client{first, second} {
		if results[i].Status == 201 {
			winner = c
		} else if results[i].Str("error", "code") != "SHIFT_ALREADY_OPEN" {
			t.Fatalf("kode: %s", results[i].Body)
		}
	}
	other := owner.Register()
	if r := winner.Post("/api/v1/cashier/sessions", JSON{"register_id": other, "opening_cash_rp": "0"}); r.Status != 409 {
		t.Fatalf("shift kedua user sama: %d %s", r.Status, r.Body)
	}
	if r := owner.Do("PATCH", "/api/v1/registers/"+register, JSON{"is_active": false}, "If-Match", "1"); r.Status != 409 {
		t.Fatalf("nonaktif saat shift open: %d %s", r.Status, r.Body)
	}
}

func TestCloseComputesExpectedAndVariance(t *testing.T) {
	a := testkit.NewApp(t)
	owner, kasir, other := a.As("OWNER"), a.As("CASHIER"), a.As("CASHIER")
	register := owner.Register()
	session := kasir.OpenShift(register, "200000")
	record(t, a, session, kasir.UserID, "IN", 207000)

	if r := kasir.Do("GET", "/api/v1/cashier/sessions/current", nil); r.Str("data", "expected_cash_rp") != "407000" || r.Str("data", "id") != session {
		t.Fatalf("current: %s", r.Body)
	}
	if r := other.Do("GET", "/api/v1/cashier/sessions/"+session, nil); r.Status != 404 {
		t.Fatalf("kasir lain lihat: %d", r.Status)
	}
	if r := other.CloseShift(session, "407000", ""); r.Status != 404 {
		t.Fatalf("kasir lain tutup: %d %s", r.Status, r.Body)
	}
	if r := kasir.CloseShift(session, "406000", ""); r.Status != 422 {
		t.Fatalf("selisih tanpa catatan: %d %s", r.Status, r.Body)
	}
	r := kasir.CloseShift(session, "406000", "uang kembalian kurang")
	if r.Status != 200 || r.Str("data", "status") != "CLOSED" || r.Str("data", "expected_cash_rp") != "407000" ||
		r.Str("data", "variance_rp") != "-1000" || r.Str("data", "actual_cash_rp") != "406000" {
		t.Fatalf("tutup: %d %s", r.Status, r.Body)
	}
	if again := kasir.CloseShift(session, "406000", "x"); again.Status != 409 || again.Str("error", "code") != "SHIFT_CLOSED" {
		t.Fatalf("tutup kedua: %d %s", again.Status, again.Body)
	}
	err := pgx.BeginFunc(t.Context(), a.Pool, func(tx pgx.Tx) error {
		_, err := cashier.LockOpenSession(t.Context(), tx, uuid.MustParse(session), kasir.UserID)
		return err
	})
	if err == nil {
		t.Fatal("shift tertutup masih bisa dikunci")
	}
	if _, err := a.Pool.Exec(t.Context(), `UPDATE cash_movements SET amount_rp=1`); err == nil {
		t.Fatal("cash movement bisa diubah")
	}
}

func TestEmergencyClose(t *testing.T) {
	a := testkit.NewApp(t)
	owner, kasir := a.As("OWNER"), a.As("CASHIER")
	session := kasir.OpenShift(owner.Register(), "50000")
	if r := owner.CloseShift(session, "50000", ""); r.Status != 422 {
		t.Fatalf("darurat tanpa alasan: %d %s", r.Status, r.Body)
	}
	if r := owner.CloseShift(session, "50000", "kasir pulang mendadak"); r.Status != 200 {
		t.Fatalf("darurat: %d %s", r.Status, r.Body)
	}
	var n int
	if err := a.Owner.QueryRow(t.Context(), `SELECT count(*) FROM audit_logs WHERE action='shift.emergency_close' AND reason='kasir pulang mendadak'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("audit: %d %v", n, err)
	}
}
