package integration

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/pos/backend/internal/config"
)

func (e *env) loginWith(username, pass string) response {
	return e.do("POST", "/auth/login", "", map[string]any{"username": username, "password": pass, "device_code": "dev-medium", "device_name": "dev", "device_fingerprint": "fingerprint-medium-000"})
}

func TestS01LockoutCounterRestartsAfterExpiry(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	if _, err := e.db.Exec(context.Background(), `UPDATE users SET failed_login_count=5,locked_until=now()-interval '1 minute' WHERE username=$1`, s.username); err != nil {
		t.Fatal(err)
	}
	status(t, e.loginWith(s.username, "salah-ketik-sekali"), http.StatusUnauthorized, "satu salah ketik")
	status(t, e.loginWith(s.username, password), http.StatusOK, "tidak terkunci lagi")
}

func TestS02AccountStateHiddenWithoutPassword(t *testing.T) {
	e := newEnv(t)
	s := e.newStore()
	cashier := s.user("cashier")
	if _, err := e.db.Exec(context.Background(), `UPDATE users SET status='inactive' WHERE username=$1`, cashier); err != nil {
		t.Fatal(err)
	}
	equal(t, e.loginWith(cashier, "bukan-sandinya-123").Code, "invalid_credentials", "sandi salah")
	equal(t, e.loginWith(cashier, password).Code, "account_inactive", "sandi benar")
}

func TestS03PublicAuthEndpointsAreRateLimited(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.LoginRateLimit = 2 })
	for _, path := range []string{"/auth/register", "/auth/bootstrap", "/auth/refresh"} {
		var last response
		for i := 0; i < 40; i++ {
			last = e.do("POST", path, "", map[string]any{})
		}
		status(t, last, http.StatusTooManyRequests, path)
	}
}

func TestS04LongPasswordRejectedNotCrashing(t *testing.T) {
	e := newEnv(t)
	long := strings.Repeat("a", 80)
	r := e.do("POST", "/auth/register", "", map[string]any{"store_name": "Toko", "business_type": "grocery", "username": "u" + short(), "full_name": "Nama", "password": long})
	status(t, r, http.StatusUnprocessableEntity, "register 80 byte")
	s := e.newStore()
	roleID := s.text(`SELECT id::text FROM roles WHERE store_id=$1 AND code='cashier'`, s.id)
	status(t, e.do("POST", "/admin/users", s.owner, map[string]any{"role_id": roleID, "username": "k" + short(), "full_name": "Nama", "password": long}), http.StatusUnprocessableEntity, "buat user")
	cashier := s.user("cashier")
	id := s.text(`SELECT id::text FROM users WHERE username=$1`, cashier)
	status(t, e.do("POST", "/admin/users/"+id+"/reset-password", s.owner, map[string]any{"password": long}), http.StatusUnprocessableEntity, "reset")
}

func TestS05QueriesFollowRequestCancellation(t *testing.T) {
	e := newEnv(t)
	if !e.router.ContextWithFallback {
		t.Fatal("gin.Context tidak meneruskan pembatalan request ke query")
	}
	equal(t, e.count(`SELECT 1`), 1, "pool")
}

func TestS06DatabaseFailureIsNotReportedAsBadPassword(t *testing.T) {
	e := newEnv(t)
	e.db.Close()
	status(t, e.loginWith("siapa-saja", "kata-sandi-apa-saja"), http.StatusInternalServerError, "database mati")
}
