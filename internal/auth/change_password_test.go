package auth_test

import (
	"testing"
	"time"

	"github.com/pos/backend/internal/testkit"
)

const nextPassword = "sandi-baru-98765"

func TestChangeOwnPassword(t *testing.T) {
	a := testkit.NewApp(t)
	id, username := a.CreateUser("CASHIER")
	here, _ := a.Login(username, testkit.Password)
	there, _ := a.Login(username, testkit.Password)
	change := func(current, next string) testkit.Response {
		return here.Do("POST", "/api/v1/auth/change-password", testkit.JSON{"current_password": current, "new_password": next})
	}

	for name, in := range map[string][3]string{
		"password lama salah": {"salah-sekali-123", nextPassword, "current_password"},
		"terlalu pendek":      {testkit.Password, "pendek", "new_password"},
		"sama dengan lama":    {testkit.Password, testkit.Password, "new_password"},
	} {
		r := change(in[0], in[1])
		if r.Status != 422 || r.Str("error", "details", 0, "field") != in[2] {
			t.Fatalf("%s: %d %s", name, r.Status, r.Body)
		}
	}
	if r := here.Do("GET", "/api/v1/auth/me", nil); r.Status != 200 {
		t.Fatalf("sesi hilang setelah salah: %d", r.Status)
	}

	if r := change(testkit.Password, nextPassword); r.Status != 204 {
		t.Fatalf("ganti: %d %s", r.Status, r.Body)
	}
	if r := here.Do("GET", "/api/v1/auth/me", nil); r.Status != 200 {
		t.Fatalf("sesi ini: %d", r.Status)
	}
	if r := there.Do("GET", "/api/v1/auth/me", nil); r.Status != 401 {
		t.Fatalf("sesi lain masih hidup: %d", r.Status)
	}
	if _, r := a.Login(username, testkit.Password); r.Status != 401 {
		t.Fatalf("password lama: %d", r.Status)
	}
	if _, r := a.Login(username, nextPassword); r.Status != 200 {
		t.Fatalf("password baru: %d", r.Status)
	}
	var count int
	if err := a.Owner.QueryRow(t.Context(), `SELECT count(*) FROM audit_logs WHERE action='user.change_password' AND actor_id=$1
		AND before_data IS NULL AND after_data IS NULL`, id).Scan(&count); err != nil || count != 1 {
		t.Fatalf("audit: %d %v", count, err)
	}
}

func TestChangePasswordIsRateLimited(t *testing.T) {
	a := testkit.NewApp(t)
	client := a.As("CASHIER")
	try := func() int {
		return client.Do("POST", "/api/v1/auth/change-password",
			testkit.JSON{"current_password": "salah-sekali-123", "new_password": nextPassword}).Status
	}
	for i := range 10 {
		if got := try(); got != 422 {
			t.Fatalf("percobaan %d: %d", i+1, got)
		}
	}
	if got := try(); got != 429 {
		t.Fatalf("ke-11: %d", got)
	}
	a.Clock.Advance(time.Minute)
	if got := try(); got != 422 {
		t.Fatalf("setelah jendela: %d", got)
	}
}
