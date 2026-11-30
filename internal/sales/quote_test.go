package sales_test

import (
	"testing"

	"github.com/pos/backend/internal/testkit"
)

type JSON = testkit.JSON
type Line = testkit.Line

// stocked: kopi 5 dus Rp750.000 di toko dengan shift terbuka.
func stocked(t *testing.T) (testkit.Shop, testkit.Product) {
	t.Helper()
	shop := testkit.NewShop(testkit.NewApp(t))
	coffee := shop.Owner.Coffee()
	shop.Owner.Opening(coffee.ID, coffee.PU[2], "5", "750000")
	return shop, coffee
}

func mixedCart(p testkit.Product) []Line {
	return []Line{line(p.PU[0], "3"), line(p.PU[1], "2"), line(p.PU[2], "1")}
}

func code(t *testing.T, r testkit.Response, status int, want string) {
	t.Helper()
	if r.Status != status || r.Str("error", "code") != want {
		t.Fatalf("mau %d %s, dapat %d %s", status, want, r.Status, r.Body)
	}
}

func TestQuoteMatchesContractExample(t *testing.T) {
	shop, coffee := stocked(t)
	r := shop.Quote(mixedCart(coffee)...)
	if r.Status != 200 || r.Str("data", "total_rp") != "207000" || r.Get("data", "requires_eligibility_confirmation") != false ||
		r.Str("data", "policy_version") != "1" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	for i, want := range []struct{ base, price, total string }{{"3", "2000", "6000"}, {"20", "18000", "36000"}, {"100", "165000", "165000"}} {
		if r.Str("data", "items", i, "base_qty") != want.base || r.Str("data", "items", i, "unit_price_rp") != want.price ||
			r.Str("data", "items", i, "line_total_rp") != want.total || r.Str("data", "items", i, "inventory_version") != "2" {
			t.Fatalf("baris %d: %s", i, r.Body)
		}
	}
	if r.Len("data", "unpack_plan") != 2 || r.Str("data", "unpack_plan", 0, "parent_product_unit_id") != coffee.PU[2] ||
		r.Str("data", "unpack_plan", 1, "parent_product_unit_id") != coffee.PU[1] || r.Str("data", "unpack_plan", 1, "parent_quantity") != "1" {
		t.Fatalf("rencana: %s", r.Body)
	}
	if got := shop.Owner.Do("GET", "/api/v1/inventory/"+coffee.ID, nil); got.Str("data", "version") != "2" || got.Str("data", "buckets", 0, "quantity") != "5" {
		t.Fatalf("quote mengubah stok: %s", got.Body)
	}
	for _, word := range []string{"cogs", "value_rp", "cost"} {
		if contains(r.Body, word) {
			t.Fatalf("quote membocorkan %s", word)
		}
	}
}

func TestQuoteRejections(t *testing.T) {
	shop, coffee := stocked(t)
	loose := shop.Owner.Coffee()
	shop.Owner.Opening(loose.ID, loose.PU[0], "120", "120000")
	code(t, shop.Quote(line(loose.PU[2], "1")), 409, "PACKAGE_UNAVAILABLE") // AT-06
	if r := shop.Quote(line(loose.PU[0], "3")); r.Status != 200 || r.Len("data", "unpack_plan") != 0 {
		t.Fatalf("3 sachet: %s", r.Body)
	}
	code(t, shop.Quote(line(coffee.PU[2], "6")), 409, "INSUFFICIENT_STOCK")
	code(t, shop.Quote(line(coffee.PU[0], "1"), line(coffee.PU[0], "2")), 422, "VALIDATION_ERROR")
	code(t, shop.Quote(line(coffee.PU[0], "1.5")), 422, "VALIDATION_ERROR")
	code(t, shop.Quote(line(coffee.PU[0], "0")), 422, "VALIDATION_ERROR")
	code(t, shop.Quote(line(coffee.PU[0], "1e3")), 422, "VALIDATION_ERROR")
	code(t, shop.Quote(), 422, "VALIDATION_ERROR")

	// Baris bernilai 0 setelah pembulatan.
	rice := shop.Owner.Rice()
	shop.Owner.Opening(rice.ID, rice.PU[0], "3000", "37000")
	shop.Owner.Do("PATCH", "/api/v1/products/"+rice.ID+"/units/"+rice.PU[1]+"/price", JSON{"selling_price_rp": "1", "reason": "uji"}, "If-Match", "1")
	code(t, shop.Quote(line(rice.PU[1], "0.25")), 422, "VALIDATION_ERROR")

	// Rencana manual percuma ditolak.
	r := shop.Cashier.Do("POST", "/api/v1/sales/quote", JSON{"cashier_session_id": shop.Shift,
		"items":       []JSON{{"product_unit_id": coffee.PU[2], "quantity": "1"}},
		"unpack_plan": []JSON{{"parent_product_unit_id": coffee.PU[2], "parent_quantity": "1", "child_product_unit_id": coffee.PU[1]}}})
	code(t, r, 422, "INVALID_UNPACK_PLAN")

	// Produk nonaktif.
	shop.Owner.Do("PATCH", "/api/v1/products/"+loose.ID, JSON{"is_active": false}, "If-Match", "1")
	code(t, shop.Quote(line(loose.PU[0], "1")), 422, "UNIT_NOT_SELLABLE")
	code(t, shop.Quote(line("00000000-0000-0000-0000-000000000000", "1")), 422, "UNIT_NOT_SELLABLE")

	// Shift orang lain dan shift tertutup.
	other := shop
	other.Cashier = shop.App.As("CASHIER")
	if r := other.Quote(line(coffee.PU[0], "1")); r.Status != 404 {
		t.Fatalf("shift orang lain: %d %s", r.Status, r.Body)
	}
	shop.Cashier.CloseShift(shop.Shift, "200000", "")
	code(t, shop.Quote(line(coffee.PU[0], "1")), 409, "SHIFT_CLOSED")
}

func restrictedProduct(shop testkit.Shop) testkit.Product {
	body, units, cat := shop.Owner.ProductSpec("PACKAGED", "TOBACCO", "COUNT", []string{"1"}, []string{"30000"})
	body["units"].([]JSON)[0]["restricted_packaging_code"] = "PACK"
	p := shop.Owner.CreateProduct(body, units, cat)
	shop.Owner.Opening(p.ID, p.PU[0], "10", "250000")
	return p
}

func setEligible(shop testkit.Shop, eligible bool) {
	current := shop.Owner.Do("GET", "/api/v1/settings/compliance", nil)
	r := shop.Owner.Do("PATCH", "/api/v1/settings/compliance", JSON{"restricted_sales_eligible": eligible, "reason": "tinjauan"},
		"If-Match", current.Str("data", "version"))
	if r.Status != 200 {
		shop.App.T.Fatalf("compliance: %d %s", r.Status, r.Body)
	}
}

func TestQuoteRestricted(t *testing.T) {
	shop := testkit.NewShop(testkit.NewApp(t))
	p := restrictedProduct(shop)
	code(t, shop.Quote(line(p.PU[0], "1")), 422, "RESTRICTED_SALE")
	setEligible(shop, true)
	if r := shop.Quote(line(p.PU[0], "1")); r.Status != 200 || r.Get("data", "requires_eligibility_confirmation") != true {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
}
