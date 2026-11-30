package auth_test

import (
	"testing"

	"github.com/pos/backend/internal/testkit"
)

// Kasir tidak boleh membaca pengaturan toko, tetapi perlu zona waktunya.
func TestSessionCarriesStoreTimezone(t *testing.T) {
	a := testkit.NewApp(t)
	_, username := a.CreateUser("CASHIER")
	cashier, login := a.Login(username, testkit.Password)
	if login.Str("data", "timezone") != "Asia/Jakarta" {
		t.Fatalf("login: %s", login.Body)
	}
	owner := a.As("OWNER")
	if r := owner.Do("PATCH", "/api/v1/settings/store", map[string]any{"timezone": "Asia/Makassar"}, "If-Match", "1"); r.Status != 200 {
		t.Fatal(r.Body)
	}
	if r := cashier.Do("GET", "/api/v1/auth/me", nil); r.Str("data", "timezone") != "Asia/Makassar" {
		t.Fatalf("me: %s", r.Body)
	}
}
