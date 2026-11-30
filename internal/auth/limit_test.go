package auth_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/testkit"
)

func TestLoginIsAlsoLimitedPerAddress(t *testing.T) {
	a := testkit.NewApp(t, func(d *httpx.Deps) { d.Cfg.LoginAddressLimit = 4 })
	_, username := a.CreateUser("CASHIER")
	// Tiap tebakan memakai identitas lain, jadi batas per identitas tidak kena.
	for i := range 4 {
		if _, r := a.Login(fmt.Sprintf("tebakan%d", i), "salah-sekali-123"); r.Status != 401 {
			t.Fatalf("percobaan %d: %d %s", i, r.Status, r.Body)
		}
	}
	if _, r := a.Login(username, testkit.Password); r.Status != 429 || r.Str("error", "code") != "RATE_LIMITED" {
		t.Fatalf("percobaan ke-5: %d %s", r.Status, r.Body)
	}
	a.Clock.Advance(time.Minute + time.Second)
	if _, r := a.Login(username, testkit.Password); r.Status != 200 {
		t.Fatalf("setelah jendela: %d %s", r.Status, r.Body)
	}
}
