package catalog_test

import (
	"testing"

	"github.com/pos/backend/internal/testkit"
)

type JSON = testkit.JSON

func TestCreateProductAggregate(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	body, units, cat := owner.ProductSpec("PACKAGED", "GENERAL", "COUNT", []string{"1", "10", "100"}, []string{"2000", "18000", "165000"})
	body["units"].([]JSON)[0]["barcodes"] = []string{"0012345678901"}
	p := owner.CreateProduct(body, units, cat)

	r := owner.Do("GET", "/api/v1/products/"+p.ID, nil)
	if r.Status != 200 || r.Len("data", "units") != 3 || r.Len("data", "packaging_edges") != 2 || r.Header.Get("ETag") != `"1"` {
		t.Fatalf("detail %d %s", r.Status, r.Body)
	}
	var baseQty string
	var version int
	if err := a.Owner.QueryRow(t.Context(), `SELECT base_qty::text, version FROM inventories WHERE product_id=$1`, p.ID).Scan(&baseQty, &version); err != nil || baseQty != "0.000000" || version != 1 {
		t.Fatalf("inventory: %s %d %v", baseQty, version, err)
	}
	var history int
	if err := a.Owner.QueryRow(t.Context(), `SELECT count(*) FROM product_price_history`).Scan(&history); err != nil || history != 3 {
		t.Fatalf("history %d %v", history, err)
	}

	// Barcode bentrok: tidak ada produk setengah jadi.
	other, otherUnits, _ := owner.ProductSpec("PACKAGED", "GENERAL", "COUNT", []string{"1"}, []string{"500"})
	_ = otherUnits
	other["units"].([]JSON)[0]["barcodes"] = []string{"0012345678901"}
	if r := owner.Do("POST", "/api/v1/products", other); r.Status != 409 || r.Str("error", "code") != "DUPLICATE_BARCODE" {
		t.Fatalf("barcode %d %s", r.Status, r.Body)
	}
	other["units"].([]JSON)[0]["barcodes"] = []string{}
	other["sku"] = "  " + lower(body["sku"].(string))
	if r := owner.Do("POST", "/api/v1/products", other); r.Status != 409 || r.Str("error", "code") != "DUPLICATE_SKU" {
		t.Fatalf("sku %d %s", r.Status, r.Body)
	}
	var products int
	if err := a.Owner.QueryRow(t.Context(), `SELECT count(*) FROM products`).Scan(&products); err != nil || products != 1 {
		t.Fatalf("produk tersisa %d %v", products, err)
	}
	other["sku"] = "LAIN-1"
	other["packaging_edges"] = []JSON{}
	other["actor_id"] = "x"
	if r := owner.Do("POST", "/api/v1/products", other); r.Status != 400 {
		t.Fatalf("field asing %d", r.Status)
	}
	delete(other, "actor_id")
	other["units"].([]JSON)[0]["factor"] = "2"
	if r := owner.Do("POST", "/api/v1/products", other); r.Status != 422 {
		t.Fatalf("graph %d %s", r.Status, r.Body)
	}
}

func TestPriceNeedsPricingPermission(t *testing.T) {
	a := testkit.NewApp(t)
	owner, admin, priced := a.As("OWNER"), a.As("ADMIN"), a.As("ADMIN", "PRICING")
	body, units, cat := owner.ProductSpec("PACKAGED", "GENERAL", "COUNT", []string{"1"}, []string{"2000"})
	p := admin.CreateProduct(body, units, cat)
	r := admin.Do("GET", "/api/v1/products/"+p.ID, nil)
	if r.Get("data", "units", 0, "selling_price_rp") != nil || r.Get("data", "units", 0, "is_sellable") != false {
		t.Fatalf("admin tanpa PRICING: %s", r.Body)
	}
	body["sku"] = "BERHARGA"
	p2 := priced.CreateProduct(body, units, cat)
	r = priced.Do("GET", "/api/v1/products/"+p2.ID, nil)
	if r.Str("data", "units", 0, "selling_price_rp") != "2000" || r.Get("data", "units", 0, "is_sellable") != true {
		t.Fatalf("admin+PRICING: %s", r.Body)
	}
}

func restrictedSpec(c *testkit.Client, code string) (JSON, []string, string) {
	body, units, cat := c.ProductSpec("PACKAGED", "TOBACCO", "COUNT", []string{"1"}, []string{"30000"})
	if code != "" {
		body["units"].([]JSON)[0]["restricted_packaging_code"] = code
	}
	return body, units, cat
}

func TestRestrictedProducts(t *testing.T) {
	a := testkit.NewApp(t)
	owner, admin := a.As("OWNER"), a.As("ADMIN")

	stick := owner.CreateProduct(restrictedSpec(owner, "STICK"))
	if r := owner.Do("GET", "/api/v1/products/"+stick.ID, nil); r.Get("data", "units", 0, "is_sellable") != false {
		t.Fatalf("rokok batang bisa dijual: %s", r.Body)
	}
	pack := owner.CreateProduct(restrictedSpec(owner, "PACK"))
	if r := owner.Do("GET", "/api/v1/products/"+pack.ID, nil); r.Get("data", "units", 0, "is_sellable") != true ||
		r.Str("data", "units", 0, "restricted_packaging_code") != "PACK" {
		t.Fatalf("bungkus: %s", r.Body)
	}
	// ADMIN boleh membuat, tetapi kodenya diabaikan sehingga belum bisa dijual.
	body, units, cat := restrictedSpec(owner, "PACK")
	byAdmin := admin.CreateProduct(body, units, cat)
	if r := owner.Do("GET", "/api/v1/products/"+byAdmin.ID, nil); r.Get("data", "units", 0, "restricted_packaging_code") != nil ||
		r.Get("data", "units", 0, "is_sellable") != false {
		t.Fatalf("admin: %s", r.Body)
	}

	// Pindah ke kategori biasa hanya boleh oleh compliance.write.
	general := owner.Category("GENERAL")
	path := "/api/v1/products/" + pack.ID
	if r := admin.Do("PATCH", path, JSON{"category_id": general}, "If-Match", "1"); r.Status != 403 {
		t.Fatalf("admin pindah kategori: %d %s", r.Status, r.Body)
	}
	if r := admin.Do("PATCH", path, JSON{"name": "Nama Baru"}, "If-Match", "1"); r.Status != 200 {
		t.Fatalf("admin ubah nama: %d %s", r.Status, r.Body)
	}
	if r := owner.Do("PATCH", path, JSON{"category_id": general}, "If-Match", "2"); r.Status != 200 {
		t.Fatalf("owner pindah kategori: %d %s", r.Status, r.Body)
	}
}

func TestCategoryClassChangeDisablesProhibitedUnits(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	coffee := owner.Coffee()
	r := owner.Do("PATCH", "/api/v1/categories/"+coffee.Category, JSON{"regulatory_class": "TOBACCO"}, "If-Match", "1")
	if r.Status != 200 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	got := owner.Do("GET", "/api/v1/products/"+coffee.ID, nil)
	for i := 0; i < 3; i++ {
		if got.Get("data", "units", i, "is_sellable") != false || got.Get("data", "units", i, "is_active") != true {
			t.Fatalf("unit %d: %s", i, got.Body)
		}
	}
}

func TestUnitConfiguration(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	coffee := owner.Coffee()
	path := "/api/v1/products/" + coffee.ID + "/unit-configuration"
	units := coffee.Body["units"].([]JSON)
	for _, u := range units {
		delete(u, "selling_price_rp")
		delete(u, "barcodes")
	}
	// Sebelum ada histori: struktur boleh diganti (buang dus).
	config := JSON{"base_unit_id": coffee.Units[0], "inventory_mode": "PACKAGED",
		"units": units[:2], "packaging_edges": coffee.Body["packaging_edges"].([]JSON)[:1]}
	if r := owner.Do("PUT", path, config); r.Status != 428 {
		t.Fatalf("tanpa If-Match %d", r.Status)
	}
	r := owner.Do("PUT", path, config, "If-Match", "1")
	if r.Status != 200 || r.Len("data", "units") != 2 || r.Str("data", "version") != "2" {
		t.Fatalf("ganti: %d %s", r.Status, r.Body)
	}
	for i := 0; i < 2; i++ {
		if r.Str("data", "units", i, "id") != coffee.PU[i] || r.Get("data", "units", i, "selling_price_rp") == nil {
			t.Fatalf("id/harga lama hilang: %s", r.Body)
		}
	}
	units[0]["selling_price_rp"] = "9999"
	if r := owner.Do("PUT", path, config, "If-Match", "2"); r.Status != 422 {
		t.Fatalf("ubah harga lewat konfigurasi: %d %s", r.Status, r.Body)
	}
	delete(units[0], "selling_price_rp")

	// Setelah ada histori: hanya flag.
	makeHistory(owner, coffee)
	units[1]["factor"] = "12"
	config["packaging_edges"] = []JSON{{"parent_unit_id": coffee.Units[1], "child_unit_id": coffee.Units[0], "child_count": "12"}}
	if r := owner.Do("PUT", path, config, "If-Match", "2"); r.Status != 409 || r.Str("error", "code") != "UNIT_IMMUTABLE" {
		t.Fatalf("ubah faktor: %d %s", r.Status, r.Body)
	}
	units[1]["factor"] = "10"
	config["packaging_edges"] = coffee.Body["packaging_edges"].([]JSON)[:1]
	units[1]["is_sellable"] = false
	if r := owner.Do("PUT", path, config, "If-Match", "2"); r.Status != 200 {
		t.Fatalf("ubah flag: %d %s", r.Status, r.Body)
	}
	if r := owner.Do("PATCH", "/api/v1/products/"+coffee.ID, JSON{"sku": "BARU"}, "If-Match", "3"); r.Status != 409 {
		t.Fatalf("sku setelah histori: %d %s", r.Status, r.Body)
	}
	// Dimensi unit yang dipakai tidak bisa diubah.
	if r := owner.Do("PATCH", "/api/v1/units/"+coffee.Units[0], JSON{"dimension": "MASS"}, "If-Match", "1"); r.Status != 409 || r.Str("error", "code") != "UNIT_IMMUTABLE" {
		t.Fatalf("dimensi: %d %s", r.Status, r.Body)
	}
}
