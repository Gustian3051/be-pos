package catalog

import (
	"context"
	"errors"
	"strings"

	"github.com/pos/backend/internal/platform/validator"
)

var ErrInvalidProduct = errors.New("invalid product")

type Service struct{ repo *Repository }

func NewService(repo *Repository) *Service { return &Service{repo: repo} }
func (s *Service) CreateProduct(ctx context.Context, storeID string, in ProductInput) (Product, error) {
	in.SKU = strings.TrimSpace(in.SKU)
	in.Name = strings.TrimSpace(in.Name)
	if in.ProductKind == "" {
		in.ProductKind = "stock"
	}
	if in.Metadata == nil {
		in.Metadata = map[string]any{}
	}
	if !validator.SKU(in.SKU) || in.Name == "" || in.MinimumStockMilli < 0 {
		return Product{}, ErrInvalidProduct
	}
	return s.repo.CreateProduct(ctx, storeID, in)
}
func BaseQuantity(quantityMilli, conversionFactorMilli int64) (int64, error) {
	if quantityMilli <= 0 || conversionFactorMilli <= 0 {
		return 0, ErrInvalidProduct
	}
	return quantityMilli * conversionFactorMilli / 1000, nil
}
