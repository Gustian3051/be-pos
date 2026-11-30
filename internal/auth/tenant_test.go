package auth_test

import (
	"context"
	"strings"
	"testing"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/testkit"
)

func login(a *testkit.App, body testkit.JSON, headers ...string) testkit.Response {
	return a.Anonymous().Do("POST", "/api/v1/auth/login", body, headers...)
}

func TestLoginByCodeAndByEmail(t *testing.T) {
	a := testkit.NewApp(t)
	other := a.NewBusiness()
	a.CreateUser("CASHIER")
	_, username := a.CreateUser("CASHIER")
	// Username yang sama di usaha lain adalah orang lain.
	if _, err := a.Owner.Exec(other.Ctx(), `INSERT INTO users(id,username,display_name,password_hash)
		SELECT gen_random_uuid(),username,'Orang Lain',password_hash FROM users WHERE username=$1`, username); err != nil {
		t.Fatal(err)
	}

	r := login(a, testkit.JSON{"code": strings.ToLower(a.Code), "username": username, "password": testkit.Password})
	if r.Status != 200 || r.Str("data", "business", "code") != a.Code || r.Str("data", "business", "name") == "" ||
		r.Str("data", "outlet", "name") == "" || r.Str("data", "timezone") == "" {
		t.Fatalf("kode: %d %s", r.Status, r.Body)
	}
	if r := login(other, testkit.JSON{"code": other.Code, "username": username, "password": testkit.Password}); r.Status != 200 ||
		r.Str("data", "user", "display_name") != "Orang Lain" || r.Str("data", "business", "code") != other.Code {
		t.Fatalf("usaha lain: %d %s", r.Status, r.Body)
	}
	if _, err := a.Owner.Exec(context.Background(), `UPDATE users SET email='Bos@Contoh.test' WHERE username=$1 AND business_id=$2`,
		username, a.Scope.Business); err != nil {
		t.Fatal(err)
	}
	if r := login(a, testkit.JSON{"email": "bos@contoh.test", "password": testkit.Password}); r.Status != 200 || r.Str("data", "business", "code") != a.Code {
		t.Fatalf("email: %d %s", r.Status, r.Body)
	}
}

// Kode salah, username salah, password salah dan usaha ditangguhkan tidak boleh
// bisa dibedakan.
func TestLoginFailuresLookTheSame(t *testing.T) {
	a := testkit.NewApp(t)
	other := a.NewBusiness()
	_, username := a.CreateUser("OWNER")
	attempts := []testkit.JSON{
		{"code": "ZZZZZZ", "username": username, "password": testkit.Password},
		{"code": other.Code, "username": username, "password": testkit.Password},
		{"code": a.Code, "username": "tidak-ada", "password": testkit.Password},
		{"code": a.Code, "username": username, "password": "salah-sekali-123"},
		{"email": "tidak@ada.test", "password": testkit.Password},
	}
	same := func(r testkit.Response) {
		t.Helper()
		if r.Status != 401 || r.Str("error", "code") != "INVALID_CREDENTIALS" || r.Str("error", "message") != "Kode toko, username atau password salah." {
			t.Errorf("beda: %d %s", r.Status, r.Body)
		}
	}
	for _, body := range attempts {
		same(login(a, body))
	}
	session, r := a.Login(username, testkit.Password)
	if r.Status != 200 {
		t.Fatal(r.Body)
	}
	if _, err := a.Owner.Exec(context.Background(), `UPDATE businesses SET status='SUSPENDED' WHERE id=$1`, a.Scope.Business); err != nil {
		t.Fatal(err)
	}
	same(login(a, testkit.JSON{"code": a.Code, "username": username, "password": testkit.Password}))
	if r := session.Do("GET", "/api/v1/auth/me", nil); r.Status != 401 {
		t.Errorf("sesi usaha ditangguhkan: %d", r.Status)
	}
	if r := other.As("OWNER").Do("GET", "/api/v1/auth/me", nil); r.Status != 200 {
		t.Errorf("usaha lain ikut terkunci: %d", r.Status)
	}
	for _, body := range []testkit.JSON{{"password": testkit.Password}, {"code": a.Code, "password": testkit.Password}, {"username": username, "password": testkit.Password}} {
		if r := login(a, body); r.Status != 401 {
			t.Errorf("isian tidak lengkap %v: %d", body, r.Status)
		}
	}
}

// Perangkat bersama: masuk ke usaha lain mencabut sesi lama di perangkat itu.
func TestLoginRevokesPreviousSessionOfAnotherBusiness(t *testing.T) {
	a := testkit.NewApp(t)
	other := a.NewBusiness()
	first := a.As("OWNER")
	_, username := other.CreateUser("OWNER")
	r := first.Do("POST", "/api/v1/auth/login", testkit.JSON{"code": other.Code, "username": username, "password": testkit.Password})
	if r.Status != 200 || r.Str("data", "business", "code") != other.Code {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if got := first.Do("GET", "/api/v1/auth/me", nil); got.Status != 401 {
		t.Fatalf("sesi lama masih berlaku: %d %s", got.Status, got.Body)
	}
}

func TestEmailIsNotWritableByTenants(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	if r := owner.Do("POST", "/api/v1/users", testkit.JSON{"username": "baru", "display_name": "B", "password": testkit.Password,
		"role_ids": []string{}, "email": "x@y.test"}); r.Status != 400 && r.Status != 422 {
		t.Fatalf("email diterima: %d %s", r.Status, r.Body)
	}
}

func TestCreateBusiness(t *testing.T) {
	a := testkit.NewApp(t)
	input := auth.NewBusiness{Name: "Toko Maju", Email: "bos@maju.test", Username: "bos", DisplayName: "Bu Bos", Password: testkit.Password}
	created, err := auth.CreateBusiness(context.Background(), a.Owner, input)
	if err != nil {
		t.Fatal(err)
	}
	if len(created.Code) != 6 || strings.ContainsAny(created.Code, "IO01") {
		t.Fatalf("kode: %q", created.Code)
	}
	for _, body := range []testkit.JSON{
		{"code": created.Code, "username": "bos", "password": testkit.Password},
		{"email": "bos@maju.test", "password": testkit.Password},
	} {
		r := login(a, body)
		if r.Status != 200 || r.Str("data", "business", "name") != "Toko Maju" || r.Str("data", "outlet", "name") != "Toko Maju" {
			t.Fatalf("masuk: %d %s", r.Status, r.Body)
		}
	}
	if _, err := auth.CreateBusiness(context.Background(), a.Owner, input); err == nil {
		t.Fatal("email kembar diterima")
	}
	for name, bad := range map[string]auth.NewBusiness{
		"tanpa nama":      {Email: "a@b.test", Username: "bos", DisplayName: "x", Password: testkit.Password},
		"email salah":     {Name: "n", Email: "bukan-email", Username: "bos", DisplayName: "x", Password: testkit.Password},
		"password pendek": {Name: "n", Email: "c@d.test", Username: "bos", DisplayName: "x", Password: "pendek"},
	} {
		if _, err := auth.CreateBusiness(context.Background(), a.Owner, bad); err == nil {
			t.Errorf("%s diterima", name)
		}
	}
}
