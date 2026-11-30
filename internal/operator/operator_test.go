package operator_test

import (
	"context"
	"testing"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/operator"
	"github.com/pos/backend/internal/testkit"
)

const nextPassword = "password-pulih-123"

func business(t *testing.T, a *testkit.App, name, email string) auth.CreatedBusiness {
	t.Helper()
	created, err := auth.CreateBusiness(context.Background(), a.Owner, auth.NewBusiness{
		Name: name, Email: email, Username: "pemilik", DisplayName: "Pemilik", Password: testkit.Password})
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func login(a *testkit.App, code, password string) (*testkit.Client, int) {
	c := a.Anonymous()
	r := c.Do("POST", "/api/v1/auth/login", testkit.JSON{"code": code, "username": "pemilik", "password": password})
	if r.Status == 200 {
		c.Cookies, c.CSRF = r.Cookies, r.Str("data", "csrf_token")
	}
	return c, r.Status
}

func TestResetOwnerAndStatus(t *testing.T) {
	a := testkit.NewApp(t)
	ctx := context.Background()
	one, two := business(t, a, "Satu", "satu@uji.test"), business(t, a, "Dua", "dua@uji.test")
	session, _ := login(a, one.Code, testkit.Password)
	// Pemilik terkunci: nonaktif dan kehilangan role.
	if _, err := a.Owner.Exec(ctx, `UPDATE users SET is_active=false WHERE business_id=$1`, one.Scope.Business); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Owner.Exec(ctx, `DELETE FROM user_roles WHERE business_id=$1`, one.Scope.Business); err != nil {
		t.Fatal(err)
	}
	if err := operator.ResetOwner(ctx, a.Owner, one.Code, "pendek"); err == nil {
		t.Fatal("password pendek diterima")
	}
	if err := operator.ResetOwner(ctx, a.Owner, "ZZZZZZ", nextPassword); err == nil {
		t.Fatal("kode tidak ada diterima")
	}
	if err := operator.ResetOwner(ctx, a.Owner, one.Code, nextPassword); err != nil {
		t.Fatal(err)
	}
	if r := session.Do("GET", "/api/v1/auth/me", nil); r.Status != 401 {
		t.Errorf("sesi lama: %d", r.Status)
	}
	client, status := login(a, one.Code, nextPassword)
	if status != 200 || client.Do("GET", "/api/v1/users", nil).Status != 200 {
		t.Fatalf("setelah reset: %d", status)
	}
	if _, status := login(a, two.Code, testkit.Password); status != 200 {
		t.Errorf("usaha lain berubah: %d", status)
	}

	if err := operator.SetStatus(ctx, a.Owner, one.Code, "RUSAK"); err == nil {
		t.Error("status tidak dikenal diterima")
	}
	if err := operator.SetStatus(ctx, a.Owner, one.Code, "SUSPENDED"); err != nil {
		t.Fatal(err)
	}
	if r := client.Do("GET", "/api/v1/auth/me", nil); r.Status != 401 {
		t.Errorf("ditangguhkan: %d", r.Status)
	}
	if err := operator.SetStatus(ctx, a.Owner, one.Code, "ACTIVE"); err != nil {
		t.Fatal(err)
	}
	if _, status := login(a, one.Code, nextPassword); status != 200 {
		t.Errorf("diaktifkan lagi: %d", status)
	}
	var audits int
	if err := a.Owner.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE business_id=$1 AND action LIKE 'operator.%'`,
		one.Scope.Business).Scan(&audits); err != nil || audits != 3 {
		t.Errorf("audit: %d %v", audits, err)
	}
}

func TestReconcilePerBusiness(t *testing.T) {
	a := testkit.NewApp(t)
	shop := testkit.NewShop(a)
	other := testkit.NewShop(a.NewBusiness())
	for _, s := range []testkit.Shop{shop, other} {
		coffee := s.Owner.Coffee()
		s.Owner.Opening(coffee.ID, coffee.PU[2], "5", "750000")
	}
	clean, err := operator.Reconcile(context.Background(), a.Owner)
	if err != nil || len(clean) != 2 {
		t.Fatalf("%+v %v", clean, err)
	}
	for _, r := range clean {
		if len(r.Mismatches) != 0 {
			t.Fatalf("bersih: %+v", r)
		}
	}
	if _, err := a.Owner.Exec(context.Background(), `UPDATE inventories SET value_rp=value_rp+1 WHERE business_id=$1`, other.App.Scope.Business); err != nil {
		t.Fatal(err)
	}
	got, err := operator.Reconcile(context.Background(), a.Owner)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range got {
		dirty := len(r.Mismatches) > 0
		if dirty != (r.Code == other.App.Code) {
			t.Errorf("%s: %+v", r.Code, r.Mismatches)
		}
	}
}
