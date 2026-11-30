package auth_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/testkit"
)

func roleID(t *testing.T, a *testkit.App, code string) string {
	t.Helper()
	var id string
	if err := a.Owner.QueryRow(t.Context(), `SELECT id::text FROM roles WHERE code=$1`, code).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestLoginSessionAndCSRF(t *testing.T) {
	a := testkit.NewApp(t)
	_, username := a.CreateUser("OWNER")

	c, r := a.Login("  "+strings.ToUpper(username)+" ", testkit.Password)
	if r.Status != 200 || c.CSRF == "" || len(c.Cookies) != 1 {
		t.Fatalf("login %d %s", r.Status, r.Body)
	}
	cookie := c.Cookies[0]
	if cookie.Name != "pos_session" || !cookie.HttpOnly || cookie.Path != "/" || cookie.Secure {
		t.Fatalf("cookie %+v", cookie)
	}
	me := c.Do("GET", "/api/v1/auth/me", nil)
	if me.Status != 200 || me.Str("data", "csrf_token") != c.CSRF || me.Str("data", "user", "username") != username {
		t.Fatalf("me %d %s", me.Status, me.Body)
	}
	if strings.Contains(me.Body, "password") || strings.Contains(r.Body, "argon2") {
		t.Fatal("hash bocor")
	}
	if got := c.Do("POST", "/api/v1/auth/logout", nil, "X-CSRF-Token", ""); got.Status != 403 || got.Str("error", "code") != "CSRF_INVALID" {
		t.Fatalf("tanpa CSRF %d %s", got.Status, got.Body)
	}
	if got := c.Do("POST", "/api/v1/auth/logout", nil, "Origin", "http://jahat.test"); got.Status != 403 {
		t.Fatalf("origin asing %d", got.Status)
	}
	if got := c.Do("POST", "/api/v1/auth/logout", nil); got.Status != 204 {
		t.Fatalf("logout %d %s", got.Status, got.Body)
	}
	if got := c.Do("GET", "/api/v1/auth/me", nil); got.Status != 401 || got.Str("error", "code") != "UNAUTHENTICATED" {
		t.Fatalf("sesi revoked %d %s", got.Status, got.Body)
	}
}

func TestWrongCredentialsLookTheSameAndAreRateLimited(t *testing.T) {
	a := testkit.NewApp(t)
	_, username := a.CreateUser("CASHIER")
	_, wrong := a.Login(username, "salah-sekali-123")
	_, unknown := a.Login("tidak.ada", "salah-sekali-123")
	if wrong.Status != 401 || unknown.Status != 401 || wrong.Str("error", "code") != "INVALID_CREDENTIALS" ||
		wrong.Str("error", "message") != unknown.Str("error", "message") {
		t.Fatalf("%s | %s", wrong.Body, unknown.Body)
	}
	for i := 2; i <= 10; i++ {
		a.Login(username, "salah-sekali-123")
	}
	if _, r := a.Login(username, testkit.Password); r.Status != 429 || r.Str("error", "code") != "RATE_LIMITED" {
		t.Fatalf("percobaan ke-11: %d %s", r.Status, r.Body)
	}
	a.Clock.Advance(time.Minute + time.Second)
	if _, r := a.Login(username, testkit.Password); r.Status != 200 {
		t.Fatalf("setelah jendela: %d %s", r.Status, r.Body)
	}
}

func TestSessionTimeouts(t *testing.T) {
	a := testkit.NewApp(t)
	idle := a.As("CASHIER")
	a.Clock.Advance(31 * time.Minute)
	if r := idle.Do("GET", "/api/v1/auth/me", nil); r.Status != 401 {
		t.Fatalf("idle %d", r.Status)
	}
	busy := a.As("CASHIER")
	for i := 0; i < 24; i++ { // 12 jam, aktif tiap 29 menit
		a.Clock.Advance(29 * time.Minute)
		if r := busy.Do("GET", "/api/v1/auth/me", nil); r.Status != 200 {
			t.Fatalf("aktif iterasi %d: %d", i, r.Status)
		}
	}
	a.Clock.Advance(29 * time.Minute)
	if r := busy.Do("GET", "/api/v1/auth/me", nil); r.Status != 401 {
		t.Fatalf("batas absolut %d", r.Status)
	}
}

func TestUserManagement(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	cashierRole := roleID(t, a, "CASHIER")

	if r := a.As("CASHIER").Do("GET", "/api/v1/users", nil); r.Status != 403 {
		t.Fatalf("kasir lihat users %d", r.Status)
	}
	if r := a.Anonymous().Do("GET", "/api/v1/users", nil); r.Status != 401 {
		t.Fatalf("anonim %d", r.Status)
	}

	body := map[string]any{"username": "Kasir01", "display_name": "Kasir Satu", "password": "sandi-panjang-1", "role_ids": []string{cashierRole}}
	created := owner.Do("POST", "/api/v1/users", body)
	if created.Status != 201 || created.Str("data", "username") != "kasir01" || strings.Contains(created.Body, "password") {
		t.Fatalf("create %d %s", created.Status, created.Body)
	}
	if r := owner.Do("POST", "/api/v1/users", body); r.Status != 409 || r.Str("error", "code") != "DUPLICATE_USERNAME" {
		t.Fatalf("duplikat %d %s", r.Status, r.Body)
	}
	body["username"], body["password"] = "kasir02", "pendek"
	if r := owner.Do("POST", "/api/v1/users", body); r.Status != 422 {
		t.Fatalf("password pendek %d", r.Status)
	}
	id := created.Str("data", "id")

	session, _ := a.Login("kasir01", "sandi-panjang-1")
	if r := owner.Do("POST", "/api/v1/users/"+id+"/reset-password", map[string]string{"new_password": "sandi-baru-1234"}); r.Status != 204 {
		t.Fatalf("reset %d %s", r.Status, r.Body)
	}
	if r := session.Do("GET", "/api/v1/auth/me", nil); r.Status != 401 {
		t.Fatalf("sesi setelah reset %d", r.Status)
	}

	// Role dicabut saat sesi aktif: izin langsung hilang.
	session, _ = a.Login("kasir01", "sandi-baru-1234")
	if r := owner.Do("PATCH", "/api/v1/users/"+id, map[string]any{"role_ids": []string{}}); r.Status != 428 {
		t.Fatalf("tanpa If-Match %d", r.Status)
	}
	if r := owner.Do("PATCH", "/api/v1/users/"+id, map[string]any{"role_ids": []string{}}, "If-Match", `"9"`); r.Status != 412 {
		t.Fatalf("versi usang %d %s", r.Status, r.Body)
	}
	var v int
	if err := a.Owner.QueryRow(t.Context(), `SELECT version FROM users WHERE id=$1`, id).Scan(&v); err != nil {
		t.Fatal(err)
	}
	patched := owner.Do("PATCH", "/api/v1/users/"+id, map[string]any{"role_ids": []string{}}, "If-Match", itoa(v))
	if patched.Status != 200 || patched.Header.Get("ETag") != `"`+itoa(v+1)+`"` {
		t.Fatalf("cabut role %d %s", patched.Status, patched.Body)
	}
	if r := session.Do("GET", "/api/v1/auth/me", nil); r.Status != 200 || r.Len("data", "permissions") != 0 {
		t.Fatalf("izin setelah dicabut %d %s", r.Status, r.Body)
	}
	if r := owner.Do("PATCH", "/api/v1/users/"+id, map[string]any{"is_active": false}, "If-Match", itoa(v+1)); r.Status != 200 {
		t.Fatalf("nonaktif %d %s", r.Status, r.Body)
	}
	if r := session.Do("GET", "/api/v1/auth/me", nil); r.Status != 401 {
		t.Fatalf("user nonaktif %d", r.Status)
	}
	if _, r := a.Login("kasir01", "sandi-baru-1234"); r.Status != 401 {
		t.Fatalf("login nonaktif %d", r.Status)
	}

	var leaked int
	if err := a.Owner.QueryRow(t.Context(), `SELECT count(*) FROM audit_logs
		WHERE coalesce(before_data::text,'')||coalesce(after_data::text,'') ~* 'sandi|argon2|password'`).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("audit memuat rahasia: %d %v", leaked, err)
	}
}

func TestLastActiveOwnerIsProtected(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	path := "/api/v1/users/" + owner.UserID.String()
	for _, body := range []map[string]any{{"is_active": false}, {"role_ids": []string{}}} {
		if r := owner.Do("PATCH", path, body, "If-Match", "1"); r.Status != 409 || r.Str("error", "code") != "LAST_OWNER" {
			t.Fatalf("%v: %d %s", body, r.Status, r.Body)
		}
	}
}

func TestRolesSeed(t *testing.T) {
	a := testkit.NewApp(t)
	r := a.As("OWNER").Do("GET", "/api/v1/roles", nil)
	got := map[string]int{}
	for i := 0; i < r.Len("data"); i++ {
		got[r.Str("data", i, "code")] = r.Len("data", i, "permissions")
	}
	want := map[string]int{"OWNER": 29, "ADMIN": 11, "CASHIER": 7, "PRICING": 1, "RETUR": 2, "KAS": 1, "KOREKSI": 1}
	for code, n := range want {
		if got[code] != n {
			t.Errorf("%s punya %d izin, mau %d", code, got[code], n)
		}
	}
}

func TestBootstrapOwnerOnlyOnce(t *testing.T) {
	a := testkit.NewApp(t)
	ctx := context.Background()
	if err := auth.BootstrapOwner(ctx, a.Pool, "pemilik", "Pemilik", "sandi-pemilik-1"); err != nil {
		t.Fatal(err)
	}
	if _, r := a.Login("pemilik", "sandi-pemilik-1"); r.Status != 200 {
		t.Fatalf("login bootstrap %d %s", r.Status, r.Body)
	}
	if err := auth.BootstrapOwner(ctx, a.Pool, "pemilik2", "Dua", "sandi-pemilik-1"); err == nil {
		t.Fatal("bootstrap kedua harus ditolak")
	}
}

func TestRuntimeRoleCannotRewriteAudit(t *testing.T) {
	a := testkit.NewApp(t)
	a.As("OWNER")
	for _, sql := range []string{`UPDATE audit_logs SET action='x'`, `DELETE FROM audit_logs`} {
		if _, err := a.Pool.Exec(t.Context(), sql); err == nil {
			t.Errorf("%s harus ditolak", sql)
		}
	}
}
