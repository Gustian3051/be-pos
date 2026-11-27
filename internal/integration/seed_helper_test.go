package integration

import (
	"context"
	"os"
	"testing"

	"github.com/pos/backend/internal/seed"
)

func seedTwice(t *testing.T, e *env, s *store, between func()) {
	t.Helper()
	file, err := os.Open("../../seeds/grocery_products_500.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	products, err := seed.LoadGroceryProducts(file)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	target, err := seed.ResolveStore(ctx, e.db, s.id, "")
	if err != nil {
		t.Fatal(err)
	}
	for run := 1; run <= 2; run++ {
		if _, err = seed.SeedGroceryProducts(ctx, e.db, target, products); err != nil {
			t.Fatalf("seed ke-%d: %v", run, err)
		}
		if run == 1 {
			between()
		}
	}
}
