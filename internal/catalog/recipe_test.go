package catalog_test

import (
	"testing"

	"github.com/pos/backend/internal/testkit"
)

func TestGetRecipeEmpty(t *testing.T) {
	app := testkit.NewApp(t)
	owner := app.As("OWNER")
	p := owner.Rice() // produk POOL biasa
	r := owner.Do("GET", "/api/v1/products/"+p.ID+"/recipe", nil)
	if r.Status != 200 {
		t.Fatalf("want 200 got %d: %s", r.Status, r.Body)
	}
	if r.Len("data") != 0 {
		t.Fatalf("want empty recipe, got %d", r.Len("data"))
	}
}

func TestPutRecipeValid(t *testing.T) {
	app := testkit.NewApp(t)
	owner := app.As("OWNER")

	// Bahan: produk POOL (beras sebagai pengganti susu)
	susu := owner.Rice()

	// Produk RECIPE (kopi susu)
	kopiSusu := owner.RecipeProduct()

	// PUT resep: bahan susu, qty 150
	r := owner.Do("PUT", "/api/v1/products/"+kopiSusu.ID+"/recipe", testkit.JSON{
		"lines": []testkit.JSON{
			{"ingredient_product_unit_id": susu.PU[0], "qty_per_base_unit": "150"},
		},
	})
	if r.Status != 200 {
		t.Fatalf("PUT recipe: %d %s", r.Status, r.Body)
	}

	// GET resep → panjang 1
	r = owner.Do("GET", "/api/v1/products/"+kopiSusu.ID+"/recipe", nil)
	if r.Status != 200 {
		t.Fatalf("GET recipe: %d %s", r.Status, r.Body)
	}
	if r.Len("data") != 1 {
		t.Fatalf("want 1 recipe line, got %d: %s", r.Len("data"), r.Body)
	}
	if r.Str("data", 0, "ingredient_product_unit_id") != susu.PU[0] {
		t.Fatalf("ingredient mismatch: %s", r.Body)
	}
}

func TestPutRecipeRejectRecipeIngredient(t *testing.T) {
	app := testkit.NewApp(t)
	owner := app.As("OWNER")

	// Buat dua produk RECIPE
	a := owner.RecipeProduct()
	b := owner.RecipeProduct()

	// PUT resep B dengan bahan A (RECIPE) → expect 422
	r := owner.Do("PUT", "/api/v1/products/"+b.ID+"/recipe", testkit.JSON{
		"lines": []testkit.JSON{
			{"ingredient_product_unit_id": a.PU[0], "qty_per_base_unit": "1"},
		},
	})
	if r.Status != 422 {
		t.Fatalf("want 422 for RECIPE ingredient, got %d: %s", r.Status, r.Body)
	}
}

func TestPutRecipeRejectPackagedIngredient(t *testing.T) {
	app := testkit.NewApp(t)
	owner := app.As("OWNER")

	// Bahan: produk PACKAGED
	coffee := owner.Coffee()

	// Produk RECIPE
	recipe := owner.RecipeProduct()

	// PUT resep dengan bahan PACKAGED → expect 422
	r := owner.Do("PUT", "/api/v1/products/"+recipe.ID+"/recipe", testkit.JSON{
		"lines": []testkit.JSON{
			{"ingredient_product_unit_id": coffee.PU[0], "qty_per_base_unit": "1"},
		},
	})
	if r.Status != 422 {
		t.Fatalf("want 422 for PACKAGED ingredient, got %d: %s", r.Status, r.Body)
	}
}
