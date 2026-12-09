package production_test

import (
	"testing"

	"github.com/pos/backend/internal/testkit"
)

// TestProductionPost memverifikasi alur produksi batch:
// buat stok bahan, produksi batch, verifikasi perubahan stok.
func TestProductionPost(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")

	// Setup: susu (POOL VOLUME, 2000ml stok) + kopi susu (POOL COUNT, resep 150ml susu/cup).
	setup := owner.RecipeProductionSetup()

	// Produksi 10 cup kopi susu.
	r := owner.Post("/api/v1/production-orders", testkit.JSON{
		"product_unit_id": setup.Produced.PU[0],
		"quantity":        "10",
		"notes":           "",
		"produced_at":     "2024-01-15T08:00:00Z",
	})
	if r.Status != 201 {
		t.Fatalf("POST production: want 201, got %d: %s", r.Status, r.Body)
	}

	// Respons harus memuat id dan items.
	if r.Str("data", "id") == "" {
		t.Fatalf("respons tidak memuat id: %s", r.Body)
	}
	if r.Len("data", "items") != 1 {
		t.Fatalf("want 1 item, got %d: %s", r.Len("data", "items"), r.Body)
	}

	// Stok susu: 2000 - (10 × 150) = 500.
	if stock := owner.StockOf(setup.Ingredient.ID); stock != "500" {
		t.Fatalf("susu stock: want 500, got %s", stock)
	}

	// Stok kopi susu: 0 + 10 = 10.
	if stock := owner.StockOf(setup.Produced.ID); stock != "10" {
		t.Fatalf("kopi susu stock: want 10, got %s", stock)
	}

	// GET list harus memuat satu entri.
	list := owner.Do("GET", "/api/v1/production-orders", nil)
	if list.Status != 200 || list.Len("data") != 1 {
		t.Fatalf("list: %d %s", list.Status, list.Body)
	}

	// GET detail.
	detail := owner.Do("GET", "/api/v1/production-orders/"+r.Str("data", "id"), nil)
	if detail.Status != 200 || detail.Len("data", "items") != 1 {
		t.Fatalf("detail: %d %s", detail.Status, detail.Body)
	}

	// Idempotency: request kedua dengan key yang sama mengembalikan body yang sama.
	key := testkit.Key()
	first := owner.Do("POST", "/api/v1/production-orders", testkit.JSON{
		"product_unit_id": setup.Produced.PU[0],
		"quantity":        "2",
		"notes":           "",
		"produced_at":     "2024-01-15T09:00:00Z",
	}, "Idempotency-Key", key)
	again := owner.Do("POST", "/api/v1/production-orders", testkit.JSON{
		"product_unit_id": setup.Produced.PU[0],
		"quantity":        "2",
		"notes":           "",
		"produced_at":     "2024-01-15T09:00:00Z",
	}, "Idempotency-Key", key)
	if first.Status != 201 || again.Body != first.Body {
		t.Fatalf("idempotency: %d %s | %s", first.Status, first.Body, again.Body)
	}
}

// TestProductionInsufficientIngredient memverifikasi bahwa produksi ditolak
// ketika stok bahan tidak mencukupi.
func TestProductionInsufficientIngredient(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")

	// Setup: susu 100ml saja, butuh 1500ml untuk 10 cup.
	ingredient := owner.PoolProduct("VOLUME", "10")
	owner.Opening(ingredient.ID, ingredient.PU[0], "100", "1000")
	produced := owner.PoolProduct("COUNT", "5000")
	owner.PutRecipe(produced.ID, ingredient.PU[0], "150")

	r := owner.Post("/api/v1/production-orders", testkit.JSON{
		"product_unit_id": produced.PU[0],
		"quantity":        "10",
		"notes":           "",
		"produced_at":     "2024-01-15T08:00:00Z",
	})
	if r.Status != 409 {
		t.Fatalf("want 409, got %d: %s", r.Status, r.Body)
	}
	if r.Str("error", "code") != "INSUFFICIENT_STOCK" {
		t.Fatalf("want INSUFFICIENT_STOCK, got %s", r.Str("error", "code"))
	}
}

// TestProductionRejectRecipeProduct memverifikasi bahwa produk bermode RECIPE
// ditolak karena modul ini hanya mendukung mode POOL.
func TestProductionRejectRecipeProduct(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")

	// Produk RECIPE: tidak bisa diproduksi lewat endpoint ini.
	recipeProduct := owner.RecipeProduct()

	r := owner.Post("/api/v1/production-orders", testkit.JSON{
		"product_unit_id": recipeProduct.PU[0],
		"quantity":        "10",
		"notes":           "",
		"produced_at":     "2024-01-15T08:00:00Z",
	})
	if r.Status != 422 {
		t.Fatalf("want 422, got %d: %s", r.Status, r.Body)
	}
	if r.Str("error", "code") != "INVALID_INVENTORY_MODE" {
		t.Fatalf("want INVALID_INVENTORY_MODE, got %s", r.Str("error", "code"))
	}
}
