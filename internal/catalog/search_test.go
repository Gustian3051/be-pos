package catalog_test

import (
	"net/url"
	"testing"

	"github.com/pos/backend/internal/testkit"
)

func TestIndependentPricesAndHistory(t *testing.T) {
	a := testkit.NewApp(t)
	owner, admin := a.As("OWNER"), a.As("ADMIN")
	p := owner.Coffee()
	r := owner.Do("GET", "/api/v1/products/"+p.ID, nil)
	for i, want := range []string{"2000", "18000", "165000"} {
		if got := r.Str("data", "units", i, "selling_price_rp"); got != want {
			t.Fatalf("harga %d = %s", i, got)
		}
	}
	path := "/api/v1/products/" + p.ID + "/units/" + p.PU[1] + "/price"
	body := JSON{"selling_price_rp": "18500", "reason": "penyesuaian"}
	if x := admin.Do("PATCH", path, body, "If-Match", "1"); x.Status != 403 {
		t.Fatalf("admin: %d", x.Status)
	}
	if x := owner.Do("PATCH", path, body); x.Status != 428 {
		t.Fatalf("tanpa If-Match: %d", x.Status)
	}
	x := owner.Do("PATCH", path, body, "If-Match", "1")
	if x.Status != 200 || x.Str("data", "selling_price_rp") != "18500" || x.Str("data", "price_version") != "2" || x.Header.Get("ETag") != `"2"` {
		t.Fatalf("ubah harga: %d %s", x.Status, x.Body)
	}
	if y := owner.Do("PATCH", path, body, "If-Match", "1"); y.Status != 412 {
		t.Fatalf("versi usang: %d", y.Status)
	}
	for _, bad := range []JSON{{"selling_price_rp": "0", "reason": "x"}, {"selling_price_rp": "100"}, {"selling_price_rp": 100, "reason": "x"}} {
		if y := owner.Do("PATCH", path, bad, "If-Match", "2"); y.Status != 422 {
			t.Fatalf("%v: %d %s", bad, y.Status, y.Body)
		}
	}
	h := owner.Do("GET", "/api/v1/products/"+p.ID+"/units/"+p.PU[1]+"/price-history", nil)
	if h.Len("data") != 2 || h.Str("data", 0, "new_price_rp") != "18500" || h.Str("data", 0, "old_price_rp") != "18000" || h.Str("data", 1, "price_version") != "1" {
		t.Fatalf("histori: %s", h.Body)
	}
	if y := owner.Do("GET", "/api/v1/products/"+p.ID+"/units/"+owner.Coffee().PU[0]+"/price-history", nil); y.Status != 404 {
		t.Fatalf("unit produk lain: %d", y.Status)
	}
	// Peringatan di bawah modal: modal 1500/sachet.
	owner.Opening(p.ID, p.PU[2], "5", "750000")
	low := owner.Do("PATCH", path, JSON{"selling_price_rp": "14000", "reason": "promo"}, "If-Match", "2")
	if low.Get("data", "below_cost_warning") != true {
		t.Fatalf("peringatan: %s", low.Body)
	}
	pricing := a.As("ADMIN", "PRICING")
	none := pricing.Do("PATCH", path, JSON{"selling_price_rp": "13000", "reason": "promo"}, "If-Match", "3")
	if none.Status != 200 || none.Get("data", "below_cost_warning") != nil {
		t.Fatalf("tanpa reports.cost: %d %s", none.Status, none.Body)
	}
}

func TestSettingPriceDoesNotEnableSale(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	body, units, cat := owner.ProductSpec("PACKAGED", "GENERAL", "COUNT", []string{"1"}, []string{""})
	p := owner.CreateProduct(body, units, cat)
	r := owner.Do("PATCH", "/api/v1/products/"+p.ID+"/units/"+p.PU[0]+"/price", JSON{"selling_price_rp": "500", "reason": "awal"}, "If-Match", "1")
	if r.Status != 200 || r.Str("data", "price_version") != "1" || r.Get("data", "is_sellable") != false {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}

func TestBarcodesAndLookup(t *testing.T) {
	a := testkit.NewApp(t)
	owner, cashier := a.As("OWNER"), a.As("CASHIER")
	p := owner.Coffee()
	path := "/api/v1/products/" + p.ID + "/units/" + p.PU[2] + "/barcodes"
	made := owner.Do("POST", path, JSON{"barcode": " 0012345678901 "})
	if made.Status != 201 || made.Str("data", "barcode") != "0012345678901" {
		t.Fatalf("barcode: %d %s", made.Status, made.Body)
	}
	if r := owner.Do("POST", "/api/v1/products/"+p.ID+"/units/"+p.PU[0]+"/barcodes", JSON{"barcode": "0012345678901"}); r.Status != 409 {
		t.Fatalf("duplikat: %d", r.Status)
	}
	got := cashier.Do("GET", "/api/v1/products/lookup?barcode="+url.QueryEscape(" 0012345678901\r\n"), nil)
	if got.Status != 200 || got.Str("data", "product_unit_id") != p.PU[2] || got.Str("data", "product", "id") != p.ID {
		t.Fatalf("lookup: %d %s", got.Status, got.Body)
	}
	if r := cashier.Do("GET", "/api/v1/products/lookup?barcode=12345678901", nil); r.Status != 404 {
		t.Fatalf("nol di depan harus bermakna: %d", r.Status)
	}
	if r := owner.Do("PATCH", "/api/v1/barcodes/"+made.Str("data", "id"), JSON{"is_active": false}); r.Status != 200 {
		t.Fatalf("nonaktif: %d %s", r.Status, r.Body)
	}
	if r := cashier.Do("GET", "/api/v1/products/lookup?barcode=0012345678901", nil); r.Status != 404 {
		t.Fatalf("barcode nonaktif: %d", r.Status)
	}
}

func TestProductSearch(t *testing.T) {
	a := testkit.NewApp(t)
	owner, cashier := a.As("OWNER"), a.As("CASHIER")
	names := []string{"Beras 100% Pulen", "Beras_Merah", `Garam \ Halus`, "Gula Pasir"}
	var ids []string
	for _, name := range names {
		body, units, cat := owner.ProductSpec("PACKAGED", "GENERAL", "COUNT", []string{"1"}, []string{"100"})
		body["name"] = name
		ids = append(ids, owner.CreateProduct(body, units, cat).ID)
	}
	search := func(q string) []string {
		r := cashier.Do("GET", "/api/v1/products?search="+url.QueryEscape(q), nil)
		if r.Status != 200 {
			t.Fatalf("%q: %d %s", q, r.Status, r.Body)
		}
		var got []string
		for i := 0; i < r.Len("data"); i++ {
			got = append(got, r.Str("data", i, "name"))
		}
		return got
	}
	for q, want := range map[string]string{"%": names[0], "_": names[1], `\`: names[2], "gula": names[3]} {
		if got := search(q); len(got) != 1 || got[0] != want {
			t.Errorf("%q => %v", q, got)
		}
	}
	first := cashier.Do("GET", "/api/v1/products?limit=3", nil)
	next := cashier.Do("GET", "/api/v1/products?limit=3&cursor="+first.Str("meta", "next_cursor"), nil)
	if first.Len("data") != 3 || next.Len("data") != 1 || next.Str("data", 0, "name") != "Gula Pasir" {
		t.Fatalf("cursor: %s", next.Body)
	}

	// View jual menyembunyikan unit yang tidak bisa dijual.
	coffee := owner.Coffee()
	units := coffee.Body["units"].([]JSON)
	for _, u := range units {
		delete(u, "selling_price_rp")
		delete(u, "barcodes")
	}
	units[2]["is_sellable"] = false
	owner.Do("PUT", "/api/v1/products/"+coffee.ID+"/unit-configuration", JSON{"base_unit_id": coffee.Units[0],
		"inventory_mode": "PACKAGED", "units": units, "packaging_edges": coffee.Body["packaging_edges"]}, "If-Match", "1")
	r := cashier.Do("GET", "/api/v1/products?sellable=true&category_id="+coffee.Category, nil)
	if r.Len("data") != 1 || r.Len("data", 0, "units") != 2 {
		t.Fatalf("sellable: %s", r.Body)
	}
	if r := cashier.Do("GET", "/api/v1/products?category_id=bukan-uuid", nil); r.Status != 422 {
		t.Fatalf("filter: %d", r.Status)
	}
}
