package seed_test

import (
	"context"
	"testing"

	"github.com/pos/backend/internal/platform/clock"
	"github.com/pos/backend/internal/seed"
	"github.com/pos/backend/internal/testkit"
)

func TestDemoCreatesTwoBusinessesOnce(t *testing.T) {
	a := testkit.NewApp(t)
	ctx := context.Background()
	first, err := seed.Demo(ctx, a.Owner, clock.Real{}, password)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 2 || first[0].Code == first[1].Code || first[0].Products < 30 || first[1].Products != first[0].Products {
		t.Fatalf("%+v", first)
	}
	// Username dan SKU sama di kedua usaha, datanya terpisah.
	for _, b := range first {
		r := a.Anonymous().Do("POST", "/api/v1/auth/login", testkit.JSON{"code": b.Code, "username": "kasir", "password": password})
		if r.Status != 200 || r.Str("data", "business", "code") != b.Code {
			t.Fatalf("%s: %d %s", b.Code, r.Status, r.Body)
		}
	}
	again, err := seed.Demo(ctx, a.Owner, clock.Real{}, "password-lain-999")
	if err != nil {
		t.Fatal(err)
	}
	if again[0].Code != first[0].Code || again[1].Code != first[1].Code || again[0].Products != 0 {
		t.Fatalf("ulang: %+v", again)
	}
	var businesses, users int
	if err := a.Owner.QueryRow(ctx, `SELECT (SELECT count(*) FROM businesses),(SELECT count(*) FROM users WHERE username='kasir')`).
		Scan(&businesses, &users); err != nil || businesses != 3 || users != 2 {
		t.Fatalf("%d %d %v", businesses, users, err)
	}
}
