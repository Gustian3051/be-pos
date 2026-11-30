package cashier_test

import (
	"testing"

	"github.com/pos/backend/internal/cashier"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/testkit"
)

func entry(shift, kind, amount, note string) testkit.JSON {
	return testkit.JSON{"cashier_session_id": shift, "kind": kind, "amount_rp": amount, "note": note}
}

func TestCashEntries(t *testing.T) {
	a := testkit.NewApp(t)
	shop := testkit.NewShop(a) // modal laci 200000
	expected := func(want string) {
		t.Helper()
		if got := shop.Cashier.Do("GET", "/api/v1/cashier/sessions/"+shop.Shift, nil).Str("data", "expected_cash_rp"); got != want {
			t.Fatalf("kas seharusnya %s, mau %s", got, want)
		}
	}
	post := func(body testkit.JSON) testkit.Response { return shop.Owner.Post("/api/v1/cash-entries", body) }

	expense := post(entry(shop.Shift, "EXPENSE", "20000", "galon"))
	if expense.Status != 201 || expense.Str("data", "number") != "KS-000001" || expense.Str("data", "direction") != "OUT" ||
		expense.Str("data", "actor_name") == "" {
		t.Fatalf("biaya: %d %s", expense.Status, expense.Body)
	}
	expected("180000")
	if r := post(entry(shop.Shift, "CAPITAL_IN", "50000", "uang receh")); r.Status != 201 || r.Str("data", "direction") != "IN" {
		t.Fatalf("masuk: %d %s", r.Status, r.Body)
	}
	expected("230000")
	if r := post(entry(shop.Shift, "OWNER_DRAW", "300000", "ambil")); r.Status != 409 || r.Str("error", "code") != "INSUFFICIENT_DRAWER_CASH" {
		t.Fatalf("melebihi laci: %d %s", r.Status, r.Body)
	}
	for name, body := range map[string]testkit.JSON{
		"nol":           entry(shop.Shift, "EXPENSE", "0", "x"),
		"tanpa catatan": entry(shop.Shift, "EXPENSE", "1000", " "),
		"jenis salah":   entry(shop.Shift, "LAIN", "1000", "x"),
	} {
		if r := post(body); r.Status != 422 {
			t.Errorf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	expected("230000")

	// Hak akses.
	if r := shop.Cashier.Post("/api/v1/cash-entries", entry(shop.Shift, "EXPENSE", "1000", "x")); r.Status != 403 {
		t.Fatalf("kasir mencatat: %d", r.Status)
	}
	list := "/api/v1/cash-entries?cashier_session_id=" + shop.Shift
	if r := shop.Cashier.Do("GET", list, nil); r.Status != 200 || r.Len("data") != 2 {
		t.Fatalf("daftar shift sendiri: %d %s", r.Status, r.Body)
	}
	if r := a.As("CASHIER").Do("GET", list, nil); r.Status != 404 {
		t.Fatalf("daftar shift orang: %d", r.Status)
	}
	if r := a.As("KAS").Post("/api/v1/cash-entries", entry(shop.Shift, "BANK_DEPOSIT", "30000", "setor")); r.Status != 201 {
		t.Fatalf("role KAS: %d %s", r.Status, r.Body)
	}
	expected("200000")

	// Pembatalan: sekali, dan pembalik tidak bisa dibalik lagi.
	reverse := func(id string) testkit.Response {
		return shop.Owner.Post("/api/v1/cash-entries/"+id+"/reverse", testkit.JSON{"note": "salah ketik"})
	}
	back := reverse(expense.Str("data", "id"))
	if back.Status != 201 || back.Str("data", "direction") != "IN" || back.Str("data", "reverses_id") != expense.Str("data", "id") {
		t.Fatalf("batal: %d %s", back.Status, back.Body)
	}
	expected("220000")
	if r := reverse(expense.Str("data", "id")); r.Status != 409 || r.Str("error", "code") != "ALREADY_REVERSED" {
		t.Fatalf("batal dua kali: %d %s", r.Status, r.Body)
	}
	if r := reverse(back.Str("data", "id")); r.Status != 422 {
		t.Fatalf("batal pembalik: %d %s", r.Status, r.Body)
	}
	if r := shop.Cashier.Do("GET", list, nil); r.Get("data", 0, "reversed") != true {
		t.Fatalf("tanda dibatalkan: %s", r.Body)
	}

	// Idempotensi.
	key := testkit.Key()
	body := entry(shop.Shift, "EXPENSE", "5000", "plastik")
	first := shop.Owner.Do("POST", "/api/v1/cash-entries", body, "Idempotency-Key", key)
	again := shop.Owner.Do("POST", "/api/v1/cash-entries", body, "Idempotency-Key", key)
	if first.Status != 201 || again.Body != first.Body {
		t.Fatalf("ulang: %s | %s", first.Body, again.Body)
	}
	expected("215000")
	other := reverseKey(shop, first.Str("data", "id"), key)
	if other.Status != 201 {
		t.Fatalf("key sama beda operasi boleh: %d %s", other.Status, other.Body)
	}
	second := post(entry(shop.Shift, "EXPENSE", "1000", "a")).Str("data", "id")
	if r := reverseKey(shop, second, key); r.Status != 409 || r.Str("error", "code") != "IDEMPOTENCY_CONFLICT" {
		t.Fatalf("key sama untuk entri lain: %d %s", r.Status, r.Body)
	}

	if got, err := inventory.Reconcile(t.Context(), a.Pool, cashier.Checks...); err != nil || len(got) != 0 {
		t.Fatalf("rekonsiliasi: %v %v", got, err)
	}

	// Setelah shift ditutup tidak ada catatan baru maupun pembatalan.
	shop.Cashier.CloseShift(shop.Shift, "219000", "")
	if r := post(entry(shop.Shift, "EXPENSE", "1000", "x")); r.Status != 409 || r.Str("error", "code") != "SHIFT_CLOSED" {
		t.Fatalf("catat setelah tutup: %d %s", r.Status, r.Body)
	}
	if r := reverse(second); r.Status != 409 || r.Str("error", "code") != "SHIFT_CLOSED" {
		t.Fatalf("batal setelah tutup: %d %s", r.Status, r.Body)
	}
}

func reverseKey(shop testkit.Shop, id, key string) testkit.Response {
	return shop.Owner.Do("POST", "/api/v1/cash-entries/"+id+"/reverse", testkit.JSON{"note": "salah"}, "Idempotency-Key", key)
}
