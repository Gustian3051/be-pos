package app_test

import (
	"context"
	"io/fs"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/google/uuid"

	"github.com/pos/backend/internal/cashier"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/purchasing"
	"github.com/pos/backend/internal/sales"
	"github.com/pos/backend/internal/testkit"
	"github.com/pos/backend/migrations"
)

// Dua usaha berjualan dan membeli bersamaan dengan SKU yang sama: nomor tiap
// usaha mulai dari 1 tanpa celah, dan masing-masing cocok.
func TestTwoBusinessesWorkConcurrently(t *testing.T) {
	a := testkit.NewApp(t)
	shops := []testkit.Shop{testkit.NewShop(a), testkit.NewShop(a.NewBusiness())}
	var wg sync.WaitGroup
	for _, shop := range shops {
		body, units, category := shop.Owner.ProductSpec("PACKAGED", "GENERAL", "COUNT", []string{"1"}, []string{"1000"})
		body["sku"] = "SAMA-1"
		product := shop.Owner.CreateProduct(body, units, category)
		shop.Owner.Opening(product.ID, product.PU[0], "100", "50000")
		supplier := shop.Owner.Supplier()
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 5 {
				if r := shop.Sell(testkit.Line{Unit: product.PU[0], Qty: "1"}); r.Status != 201 {
					t.Errorf("jual: %d %s", r.Status, r.Body)
				}
				r := shop.Owner.Post("/api/v1/purchases", J{"supplier_id": supplier,
					"items":    []J{{"product_unit_id": product.PU[0], "quantity": "1", "acquisition_cost_rp": "500", "expected_inventory_version": shop.Owner.InventoryVersion(product.ID)}},
					"payments": []J{{"method": "TRANSFER", "amount_rp": "500", "external_reference": "r"}}})
				if r.Status != 201 && r.Status != 409 {
					t.Errorf("beli: %d %s", r.Status, r.Body)
				}
			}
		}()
	}
	wg.Wait()
	var checks []inventory.Check
	checks = append(append(append(checks, purchasing.Checks...), cashier.Checks...), sales.Checks...)
	for i, shop := range shops {
		var count int
		var first, last string
		if err := a.Owner.QueryRow(t.Context(), `SELECT count(*),min(number),max(number) FROM sales WHERE business_id=$1`,
			shop.App.Scope.Business).Scan(&count, &first, &last); err != nil || count != 5 || first != "SL-000001" || last != "SL-000005" {
			t.Errorf("usaha %d: %d %s %s %v", i, count, first, last, err)
		}
		if got, err := inventory.Reconcile(shop.App.Ctx(), a.Pool, checks...); err != nil || len(got) != 0 {
			t.Errorf("rekonsiliasi %d: %v %v", i, got, err)
		}
	}
}

func TestRuntimeRoleSeesNothingWithoutScope(t *testing.T) {
	a := testkit.NewApp(t)
	shop := testkit.NewShop(a)
	other := a.NewBusiness()
	var n int
	if err := a.Pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM users)+(SELECT count(*) FROM cashier_sessions)
		+(SELECT count(*) FROM businesses)+(SELECT count(*) FROM outlets)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("tanpa scope: %d %v", n, err)
	}
	if _, err := a.Pool.Exec(context.Background(), `INSERT INTO suppliers(id,name) VALUES($1,'x')`, uuid.New()); err == nil {
		t.Error("tulis tanpa scope diterima")
	}
	if _, err := a.Pool.Exec(a.Ctx(), `INSERT INTO suppliers(id,name,business_id) VALUES($1,'x',$2)`, uuid.New(), other.Scope.Business); err == nil {
		t.Error("tulis atas nama usaha lain diterima")
	}
	// Rujukan silang ditolak oleh kunci gabungan, bukan hanya oleh aplikasi.
	if _, err := a.Pool.Exec(other.Ctx(), `INSERT INTO cash_movements(cashier_session_id,direction,amount_rp,source_type,source_id,actor_id)
		VALUES($1,'IN',1,'CASH_ENTRY',$2,$3)`, shop.Shift, uuid.New(), shop.Cashier.UserID); err == nil {
		t.Error("foreign key lintas usaha diterima")
	}
	for _, sql := range []string{
		`UPDATE businesses SET status='SUSPENDED'`, `UPDATE businesses SET code='AAAAAA'`,
		`INSERT INTO businesses(id,code,name) VALUES(gen_random_uuid(),'BBBBBB','x')`, `DELETE FROM outlets`,
	} {
		if _, err := a.Pool.Exec(a.Ctx(), sql); err == nil {
			t.Errorf("role runtime boleh: %s", sql)
		}
	}
}

// Migrasi data berikutnya harus mengubah baris semua usaha, bukan nol baris.
func TestDataMigrationTouchesEveryBusiness(t *testing.T) {
	a := testkit.NewApp(t)
	for _, app := range []*testkit.App{a, a.NewBusiness()} {
		app.As("OWNER").Coffee()
	}
	files := fstest.MapFS{"0006_uji.sql": {Data: []byte(`UPDATE products SET name = 'dimigrasi';`)}}
	if err := fs.WalkDir(migrations.Files, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(migrations.Files, path)
		if err != nil {
			return err
		}
		files[path] = &fstest.MapFile{Data: data}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(t.Context(), a.Owner, files); err != nil {
		t.Fatal(err)
	}
	var changed, businesses int
	if err := a.Owner.QueryRow(t.Context(), `SELECT count(*), count(DISTINCT business_id) FROM products WHERE name='dimigrasi'`).Scan(&changed, &businesses); err != nil || changed != 2 || businesses != 2 {
		t.Fatalf("%d baris, %d usaha, %v", changed, businesses, err)
	}
}
