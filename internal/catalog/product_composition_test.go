package catalog

import (
	"errors"
	"testing"
)

func baseProduct(kind, sku, name string) ProductInput {
	return ProductInput{
		BaseUnitID:  "00000000-0000-4000-8000-000000000001",
		SKU:         sku,
		Name:        name,
		ProductKind: kind,
	}
}

func TestSimpleProductDoesNotRequireIngredients(t *testing.T) {
	input, err := normalizeCreateProductInput(CreateProductInput{
		ProductInput: baseProduct("stock", " air-mineral ", " Air Mineral "),
	})
	if err != nil {
		t.Fatal(err)
	}
	if input.Recipe != nil {
		t.Fatal("simple stock product must not create a recipe")
	}
	if input.SKU != "AIR-MINERAL" || input.Name != "Air Mineral" {
		t.Fatalf("product was not normalized: %#v", input.ProductInput)
	}
}

func TestCompositeProductAcceptsManyIngredients(t *testing.T) {
	input, err := normalizeCreateProductInput(CreateProductInput{
		ProductInput: baseProduct("menu", "RED-VELVET", "Red Velvet"),
		Recipe: &RecipeInput{
			YieldQuantityMilli: 1_000,
			Items: []RecipeItemInput{
				{IngredientProductID: "00000000-0000-4000-8000-000000000011", QuantityMilli: 100},
				{IngredientProductID: "00000000-0000-4000-8000-000000000012", QuantityMilli: 50},
				{IngredientProductID: "00000000-0000-4000-8000-000000000013", QuantityMilli: 20},
				{IngredientProductID: "00000000-0000-4000-8000-000000000014", QuantityMilli: 10},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if input.Recipe == nil || len(input.Recipe.Items) != 4 {
		t.Fatalf("expected four recipe ingredients, got %#v", input.Recipe)
	}
}

func TestCompositeProductRequiresAtLeastOneIngredient(t *testing.T) {
	_, err := normalizeCreateProductInput(CreateProductInput{
		ProductInput: baseProduct("menu", "RED-VELVET", "Red Velvet"),
	})
	if !errors.Is(err, ErrRecipeRequired) {
		t.Fatalf("expected ErrRecipeRequired, got %v", err)
	}
}

func TestSimpleProductRejectsRecipe(t *testing.T) {
	_, err := normalizeCreateProductInput(CreateProductInput{
		ProductInput: baseProduct("stock", "AIR-MINERAL", "Air Mineral"),
		Recipe: &RecipeInput{
			YieldQuantityMilli: 1_000,
			Items:              []RecipeItemInput{{IngredientProductID: "00000000-0000-4000-8000-000000000011", QuantityMilli: 1_000}},
		},
	})
	if !errors.Is(err, ErrInvalidRecipe) {
		t.Fatalf("expected ErrInvalidRecipe, got %v", err)
	}
}

func TestCompositeProductRejectsDuplicateIngredients(t *testing.T) {
	ingredientID := "00000000-0000-4000-8000-000000000011"
	_, err := normalizeCreateProductInput(CreateProductInput{
		ProductInput: baseProduct("menu", "RED-VELVET", "Red Velvet"),
		Recipe: &RecipeInput{
			YieldQuantityMilli: 1_000,
			Items: []RecipeItemInput{
				{IngredientProductID: ingredientID, QuantityMilli: 100},
				{IngredientProductID: ingredientID, QuantityMilli: 50},
			},
		},
	})
	if !errors.Is(err, ErrInvalidRecipe) {
		t.Fatalf("expected ErrInvalidRecipe, got %v", err)
	}
}
