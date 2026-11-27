package catalog

import (
	"context"
	"errors"
	"math"
	"strings"

	"github.com/pos/backend/internal/platform/validator"
)

var ErrInvalidProduct = errors.New("invalid product")
var ErrRecipeRequired = errors.New("menu recipe is required")

type Service struct{ repo *Repository }

func NewService(repo *Repository) *Service { return &Service{repo: repo} }
func (s *Service) CreateProduct(ctx context.Context, storeID string, input CreateProductInput) (Product, error) {
	input, err := normalizeCreateProductInput(input)
	if err != nil {
		return Product{}, err
	}
	return s.repo.CreateProductBundle(ctx, storeID, input)
}

func normalizeProductUnitPrices(in *ProductUnitInput) {
	if in == nil {
		return
	}
	if in.Barcode != nil {
		barcode := strings.TrimSpace(*in.Barcode)
		if barcode == "" {
			in.Barcode = nil
		} else {
			in.Barcode = &barcode
		}
	}
	if in.SalePriceGeneral == 0 {
		in.SalePriceGeneral = in.SalePrice
	}
	if in.SalePrice == 0 {
		in.SalePrice = in.SalePriceGeneral
	}
	if in.SalePriceReseller == 0 {
		in.SalePriceReseller = in.SalePriceGeneral
	}
	if in.SalePriceAgent == 0 {
		in.SalePriceAgent = in.SalePriceReseller
	}
}

func createProductUnits(input CreateProductInput) []ProductUnitInput {
	if len(input.Units) > 0 {
		return input.Units
	}
	if input.InitialUnit != nil {
		return []ProductUnitInput{*input.InitialUnit}
	}
	return nil
}

func normalizeCreateProductUnits(in ProductInput, input CreateProductInput) ([]ProductUnitInput, error) {
	units := createProductUnits(input)
	if len(units) == 0 {
		return nil, nil
	}
	seenUnit := map[string]struct{}{}
	seenBarcode := map[string]struct{}{}
	hasBaseUnit := false
	defaultIndex := -1
	for index := range units {
		normalizeProductUnitPrices(&units[index])
		unit := units[index]
		if unit.UnitID == "" || unit.ConversionFactorMilli <= 0 ||
			unit.SalePrice < 0 || unit.SalePriceGeneral < 0 || unit.SalePriceReseller < 0 ||
			unit.SalePriceAgent < 0 || unit.PurchasePrice < 0 {
			return nil, ErrInvalidProduct
		}
		if _, exists := seenUnit[unit.UnitID]; exists {
			return nil, ErrInvalidProduct
		}
		seenUnit[unit.UnitID] = struct{}{}
		if unit.UnitID == in.BaseUnitID {
			if unit.ConversionFactorMilli != 1000 {
				return nil, ErrInvalidProduct
			}
			hasBaseUnit = true
		}
		if unit.Barcode != nil {
			barcodeKey := strings.ToLower(strings.TrimSpace(*unit.Barcode))
			if barcodeKey != "" {
				if _, exists := seenBarcode[barcodeKey]; exists {
					return nil, ErrInvalidProduct
				}
				seenBarcode[barcodeKey] = struct{}{}
			}
		}
		if unit.IsDefaultSale {
			if defaultIndex >= 0 {
				return nil, ErrInvalidProduct
			}
			defaultIndex = index
		}
	}
	if !hasBaseUnit {
		return nil, ErrInvalidProduct
	}
	if defaultIndex < 0 {
		for index := range units {
			if units[index].UnitID == in.BaseUnitID {
				units[index].IsDefaultSale = true
				break
			}
		}
	}
	return units, nil
}

// normalizeProductInput dipakai saat membuat dan mengubah produk.
func normalizeProductInput(in ProductInput) (ProductInput, error) {
	in.SKU = strings.ToUpper(strings.TrimSpace(in.SKU))
	in.Name = strings.TrimSpace(in.Name)
	in.Brand = strings.TrimSpace(in.Brand)
	in.ProductKind = strings.ToLower(strings.TrimSpace(in.ProductKind))
	if in.ProductKind == "" {
		in.ProductKind = "stock"
	}
	if in.Metadata == nil {
		in.Metadata = map[string]any{}
	}
	if in.CategoryID != nil && strings.TrimSpace(*in.CategoryID) == "" {
		in.CategoryID = nil
	}
	if in.PrimarySupplierID != nil && strings.TrimSpace(*in.PrimarySupplierID) == "" {
		in.PrimarySupplierID = nil
	}
	if in.Barcode != nil {
		barcode := strings.TrimSpace(*in.Barcode)
		if barcode == "" {
			in.Barcode = nil
		} else {
			in.Barcode = &barcode
		}
	}
	if !validator.SKU(in.SKU) || in.Name == "" || in.MinimumStockMilli < 0 ||
		!validator.OneOf(in.ProductKind, "stock", "ingredient", "menu", "medicine", "material", "service") {
		return ProductInput{}, ErrInvalidProduct
	}
	return in, nil
}

func normalizeCreateProductInput(input CreateProductInput) (CreateProductInput, error) {
	in, err := normalizeProductInput(input.ProductInput)
	if err != nil {
		return CreateProductInput{}, err
	}
	units, err := normalizeCreateProductUnits(in, input)
	if err != nil {
		return CreateProductInput{}, err
	}
	if in.ProductKind == "menu" && input.Recipe == nil {
		return CreateProductInput{}, ErrRecipeRequired
	}
	if input.Recipe != nil {
		if in.ProductKind != "menu" || input.Recipe.YieldQuantityMilli <= 0 || len(input.Recipe.Items) == 0 {
			return CreateProductInput{}, ErrInvalidRecipe
		}
		seen := make(map[string]struct{}, len(input.Recipe.Items))
		for _, item := range input.Recipe.Items {
			if item.IngredientProductID == "" || item.QuantityMilli <= 0 {
				return CreateProductInput{}, ErrInvalidRecipe
			}
			if _, exists := seen[item.IngredientProductID]; exists {
				return CreateProductInput{}, ErrInvalidRecipe
			}
			seen[item.IngredientProductID] = struct{}{}
		}
	}
	input.ProductInput = in
	input.Units = units
	if len(units) > 0 {
		initial := units[0]
		input.InitialUnit = &initial
	}
	return input, nil
}
func BaseQuantity(quantityMilli, conversionFactorMilli int64) (int64, error) {
	if quantityMilli <= 0 || conversionFactorMilli <= 0 {
		return 0, ErrInvalidProduct
	}
	if quantityMilli > math.MaxInt64/conversionFactorMilli {
		return 0, ErrInvalidProduct
	}
	v := quantityMilli * conversionFactorMilli / 1000
	if v <= 0 {
		return 0, ErrInvalidProduct
	}
	return v, nil
}
