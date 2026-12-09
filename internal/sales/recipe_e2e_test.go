package sales_test

import (
	"testing"

	"github.com/pos/backend/internal/testkit"
)

// TestRecipeIntegration is a comprehensive end-to-end test covering the full
// Recipe/BOM flow:
//
//  1. MTO (RECIPE) checkout deducts ingredients.
//  2. POOL production consumes ingredients and raises finished-goods stock.
//  3. POOL checkout from finished-goods stock.
//  4. Insufficient ingredient stock blocks RECIPE checkout.
//  5. Return of a RECIPE sale is blocked (422 RECIPE_RETURN_NOT_ALLOWED).
//  6. Purchasing a RECIPE product is blocked (422 VALIDATION_ERROR).
func TestRecipeIntegration(t *testing.T) {
	shop := testkit.NewShop(testkit.NewApp(t))
	owner := shop.Owner

	// Bahan baku: susu (POOL VOLUME), 2000ml stok awal, harga beli 10 per ml.
	susu := owner.PoolProductWithStock("VOLUME", "10", "2000", "20000")

	// Produk MTO: kopi (RECIPE), resep 30ml susu per 1 satuan dasar, harga jual 5000.
	kopi := owner.RecipeProduct()
	owner.PutRecipe(kopi.ID, susu.PU[0], "30")

	// Produk POOL: latte, resep 200ml susu per 1 cup, harga jual 15000.
	latte := owner.PoolProduct("COUNT", "15000")
	owner.PutRecipe(latte.ID, susu.PU[0], "200")

	// --- Step 1: Jual 2 kopi (MTO) → susu turun 60ml → sisa 1940 ---
	r1 := shop.Sell(line(kopi.PU[0], "2"))
	if r1.Status != 201 {
		t.Fatalf("jual 2 kopi: want 201, got %d: %s", r1.Status, r1.Body)
	}
	if stok := owner.StockOf(susu.ID); stok != "1940" {
		t.Fatalf("susu setelah jual 2 kopi: want 1940, got %s", stok)
	}
	saleID := r1.Str("data", "id")

	// --- Step 2: Produksi 5 latte → susu turun 1000ml → sisa 940; stok latte = 5 ---
	rProd := owner.Post("/api/v1/production-orders", testkit.JSON{
		"product_unit_id": latte.PU[0],
		"quantity":        "5",
		"notes":           "",
		"produced_at":     "2024-01-15T08:00:00Z",
	})
	if rProd.Status != 201 {
		t.Fatalf("produksi 5 latte: want 201, got %d: %s", rProd.Status, rProd.Body)
	}
	if stok := owner.StockOf(susu.ID); stok != "940" {
		t.Fatalf("susu setelah produksi 5 latte: want 940, got %s", stok)
	}
	if stok := owner.StockOf(latte.ID); stok != "5" {
		t.Fatalf("latte setelah produksi: want 5, got %s", stok)
	}

	// --- Step 3: Jual 3 latte (POOL) → stok latte turun 3 → sisa 2 ---
	r3 := shop.Sell(line(latte.PU[0], "3"))
	if r3.Status != 201 {
		t.Fatalf("jual 3 latte: want 201, got %d: %s", r3.Status, r3.Body)
	}
	if stok := owner.StockOf(latte.ID); stok != "2" {
		t.Fatalf("latte setelah jual 3: want 2, got %s", stok)
	}

	// --- Step 4: Jual 40 kopi → butuh 1200ml susu, ada 940 → 409 INSUFFICIENT_STOCK ---
	code(t, shop.Sell(line(kopi.PU[0], "40")), 409, "INSUFFICIENT_STOCK")

	// --- Step 5: Retur kopi (RECIPE) → 422 RECIPE_RETURN_NOT_ALLOWED ---
	detail := owner.Do("GET", "/api/v1/sales/"+saleID, nil)
	itemID := detail.Str("data", "items", 0, "id")
	retur := owner.Post("/api/v1/sales/"+saleID+"/returns", testkit.JSON{
		"reason": "coba",
		"items": []testkit.JSON{
			{"sale_item_id": itemID, "quantity": "1", "condition": "SELLABLE"},
		},
		"expected_total_rp": "5000",
		"payments":          []testkit.JSON{{"method": "QRIS", "amount_rp": "5000", "external_reference": "rf-e2e-1"}},
	})
	code(t, retur, 422, "RECIPE_RETURN_NOT_ALLOWED")

	// --- Step 6: Pembelian kopi (RECIPE) → 422 VALIDATION_ERROR ---
	supplier := owner.Supplier()
	rPurchase := owner.Post("/api/v1/purchases", testkit.JSON{
		"supplier_id": supplier,
		"items": []testkit.JSON{{
			"product_unit_id":            kopi.PU[0],
			"quantity":                   "1",
			"acquisition_cost_rp":        "5000",
			"expected_inventory_version": "1",
		}},
		"payments": []testkit.JSON{{"method": "TRANSFER", "amount_rp": "5000", "external_reference": "ref-e2e-1"}},
	})
	code(t, rPurchase, 422, "VALIDATION_ERROR")

	reconciled(t, shop.App)
}
