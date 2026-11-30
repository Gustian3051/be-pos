package seed_test

import (
	"context"
	"strings"
	"testing"

	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/clock"
	"github.com/pos/backend/internal/seed"
	"github.com/pos/backend/internal/testkit"
)

const password = "sandi-contoh-123"

func counts(t *testing.T, a *testkit.App) (users, products, registers, suppliers int) {
	t.Helper()
	if err := a.Owner.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM users),(SELECT count(*) FROM products),
		(SELECT count(*) FROM registers),(SELECT count(*) FROM suppliers)`).Scan(&users, &products, &registers, &suppliers); err != nil {
		t.Fatal(err)
	}
	return users, products, registers, suppliers
}

func TestSeed(t *testing.T) {
	a := testkit.NewApp(t)
	// Pool runtime (pos_app): seed harus jalan dengan hak yang sama dengan aplikasi.
	first, err := seed.Run(context.Background(), a.Pool, clock.Real{}, password)
	if err != nil {
		t.Fatal(err)
	}
	users, products, registers, suppliers := counts(t, a)
	if users != 7 || products < 30 || registers != 1 || suppliers != 1 || first.Products != products || len(first.Users) != 7 || len(first.Warnings) != 0 {
		t.Fatalf("%d %d %d %d %+v", users, products, registers, suppliers, first)
	}

	// Setiap role punya akun yang bisa masuk.
	covered := map[string]bool{}
	for username, roles := range map[string]string{
		"pemilik": "OWNER", "admin": "ADMIN", "kasir": "CASHIER", "harga": "ADMIN,PRICING",
		"retur": "CASHIER,RETUR", "kas": "CASHIER,KAS", "koreksi": "ADMIN,KOREKSI",
	} {
		if _, r := a.Login(username, password); r.Status != 200 {
			t.Errorf("%s: %d %s", username, r.Status, r.Body)
		}
		var got string
		if err := a.Owner.QueryRow(t.Context(), `SELECT string_agg(r.code, ',' ORDER BY r.code) FROM users u
			JOIN user_roles ur ON ur.user_id=u.id JOIN roles r ON r.id=ur.role_id WHERE u.username=$1`, username).Scan(&got); err != nil || got != roles {
			t.Errorf("%s: %q %v", username, got, err)
		}
		for _, role := range strings.Split(roles, ",") {
			covered[role] = true
		}
	}
	var total int
	if err := a.Owner.QueryRow(t.Context(), `SELECT count(*) FROM roles`).Scan(&total); err != nil || len(covered) != total {
		t.Errorf("role tercakup %d dari %d %v", len(covered), total, err)
	}

	// Data barang beragam dan konsisten.
	var multi, bulk, stocked, barcodes int
	if err := a.Owner.QueryRow(t.Context(), `SELECT
		(SELECT count(*) FROM (SELECT product_id FROM product_units GROUP BY product_id HAVING count(*) >= 3) x),
		(SELECT count(*) FROM products WHERE inventory_mode='POOL'),
		(SELECT count(*) FROM inventories WHERE base_qty > 0),
		(SELECT count(*) FROM product_barcodes WHERE length(barcode)=13)`).Scan(&multi, &bulk, &stocked, &barcodes); err != nil {
		t.Fatal(err)
	}
	if multi < 3 || bulk < 4 || stocked < 25 || barcodes < 20 {
		t.Errorf("ragam: multi %d curah %d berstok %d barcode %d", multi, bulk, stocked, barcodes)
	}
	if got, err := inventory.Reconcile(t.Context(), a.Pool); err != nil || len(got) != 0 {
		t.Errorf("rekonsiliasi: %v %v", got, err)
	}

	// Jalan kedua tidak menggandakan apa pun dan tidak mengganti password.
	again, err := seed.Run(context.Background(), a.Pool, clock.Real{}, "password-lain-999")
	if err != nil {
		t.Fatal(err)
	}
	u2, p2, r2, s2 := counts(t, a)
	if u2 != users || p2 != products || r2 != 1 || s2 != 1 || again.Products != 0 || len(again.Users) != 0 {
		t.Fatalf("ulang: %d %d %d %d %+v", u2, p2, r2, s2, again)
	}
	if _, r := a.Login("kasir", password); r.Status != 200 {
		t.Errorf("password berubah: %d", r.Status)
	}
}

func TestSeedRefusals(t *testing.T) {
	a := testkit.NewApp(t)
	if _, err := seed.Run(context.Background(), a.Pool, clock.Real{}, "pendek"); err == nil {
		t.Error("password pendek diterima")
	}
	// Toko yang sudah berjualan tidak boleh diisi data contoh.
	shop := testkit.NewShop(a)
	coffee := shop.Owner.Coffee()
	shop.Owner.Opening(coffee.ID, coffee.PU[2], "1", "150000")
	if r := shop.Sell(testkit.Line{Unit: coffee.PU[2], Qty: "1"}); r.Status != 201 {
		t.Fatal(r.Body)
	}
	before, _, _, _ := counts(t, a)
	if _, err := seed.Run(context.Background(), a.Pool, clock.Real{}, password); err == nil || !strings.Contains(err.Error(), "penjualan") {
		t.Errorf("toko berjualan: %v", err)
	}
	if after, _, _, _ := counts(t, a); after != before {
		t.Errorf("tetap menulis: %d %d", before, after)
	}
}
