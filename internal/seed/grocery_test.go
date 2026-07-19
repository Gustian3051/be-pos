package seed

import (
	"os"
	"testing"

	"github.com/pos/backend/internal/business"
)

func TestGrocerySeedContainsExactly500UniqueProducts(t *testing.T) {
	file, err := os.Open("../../seeds/grocery_products_500.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	products, err := LoadGroceryProducts(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(products) != 500 {
		t.Fatalf("expected 500 products, got %d", len(products))
	}
	if products[0].SKU != "GRC-0001" || products[len(products)-1].SKU != "GRC-0500" {
		t.Fatalf("unexpected product range: %s - %s", products[0].SKU, products[len(products)-1].SKU)
	}

	coveredCategories := map[string]struct{}{}
	for _, product := range products {
		coveredCategories[product.Category] = struct{}{}
	}
	profile, _ := business.ProfileFor(business.TypeGrocery)
	for _, category := range profile.Categories {
		if _, ok := coveredCategories[category]; !ok {
			t.Fatalf("grocery seed does not cover starter category %q", category)
		}
	}
}
