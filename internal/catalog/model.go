package catalog

import (
	"encoding/json"
	"time"
)

type Category struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	Version   int64     `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
type Unit struct {
	ID             string `json:"id"`
	Code           string `json:"code"`
	Name           string `json:"name"`
	AllowsFraction bool   `json:"allows_fraction"`
}
type Product struct {
	ID                string          `json:"id"`
	CategoryID        *string         `json:"category_id"`
	PrimarySupplierID *string         `json:"primary_supplier_id"`
	BaseUnitID        string          `json:"base_unit_id"`
	SKU               string          `json:"sku"`
	Barcode           *string         `json:"barcode"`
	Name              string          `json:"name"`
	Brand             string          `json:"brand"`
	ProductKind       string          `json:"product_kind"`
	Metadata          json.RawMessage `json:"metadata"`
	MinimumStockMilli int64           `json:"minimum_stock_milli"`
	TrackBatch        bool            `json:"track_batch"`
	HPPPerBaseMilli   int64           `json:"hpp_per_base_milli"`
	HPPMethod         string          `json:"hpp_method"`
	Status            string          `json:"status"`
	Version           int64           `json:"version"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
	// ImageURL kosong bila produk belum punya foto.
	ImageURL string `json:"image_url"`
}
type ProductUnit struct {
	ID                    string  `json:"id"`
	ProductID             string  `json:"product_id"`
	UnitID                string  `json:"unit_id"`
	UnitCode              string  `json:"unit_code"`
	UnitName              string  `json:"unit_name"`
	Barcode               *string `json:"barcode"`
	ConversionFactorMilli int64   `json:"conversion_factor_milli"`
	SalePrice             int64   `json:"sale_price"`
	SalePriceGeneral      int64   `json:"sale_price_general"`
	SalePriceReseller     int64   `json:"sale_price_reseller"`
	SalePriceAgent        int64   `json:"sale_price_agent"`
	PurchasePrice         int64   `json:"purchase_price"`
	IsDefaultSale         bool    `json:"is_default_sale"`
	Version               int64   `json:"version"`
}
type PriceRule struct {
	ID                   string     `json:"id"`
	ProductUnitID        string     `json:"product_unit_id"`
	MinimumQuantityMilli int64      `json:"minimum_quantity_milli"`
	Price                int64      `json:"price"`
	EffectiveFrom        time.Time  `json:"effective_from"`
	EffectiveUntil       *time.Time `json:"effective_until"`
}

type ProductInput struct {
	CategoryID        *string        `json:"category_id"`
	PrimarySupplierID *string        `json:"primary_supplier_id"`
	BaseUnitID        string         `json:"base_unit_id" binding:"required,uuid"`
	SKU               string         `json:"sku" binding:"required,max=64"`
	Barcode           *string        `json:"barcode"`
	Name              string         `json:"name" binding:"required,max=180"`
	Brand             string         `json:"brand"`
	ProductKind       string         `json:"product_kind" binding:"omitempty,oneof=stock ingredient menu medicine material service"`
	Metadata          map[string]any `json:"metadata"`
	MinimumStockMilli int64          `json:"minimum_stock_milli"`
	TrackBatch        bool           `json:"track_batch"`
}

type CreateProductInput struct {
	ProductInput
	InitialUnit *ProductUnitInput  `json:"initial_unit"`
	Units       []ProductUnitInput `json:"units"`
	Recipe      *RecipeInput       `json:"recipe"`
}

type RecipeItemInput struct {
	IngredientProductID string `json:"ingredient_product_id" binding:"required,uuid"`
	QuantityMilli       int64  `json:"quantity_milli" binding:"required,gt=0"`
}

type RecipeInput struct {
	// Version opsional; bila diisi harus sama dengan versi tersimpan.
	Version            int64             `json:"version"`
	YieldQuantityMilli int64             `json:"yield_quantity_milli" binding:"required,gt=0"`
	Items              []RecipeItemInput `json:"items" binding:"required,min=1,dive"`
}

type RecipeItem struct {
	ID                  string `json:"id"`
	IngredientProductID string `json:"ingredient_product_id"`
	IngredientName      string `json:"ingredient_name"`
	QuantityMilli       int64  `json:"quantity_milli"`
	HPPPerBaseMilli     int64  `json:"ingredient_hpp_per_base_milli"`
	CostTotal           int64  `json:"cost_total"`
}

type Recipe struct {
	ProductID          string       `json:"product_id"`
	YieldQuantityMilli int64        `json:"yield_quantity_milli"`
	HPPPerBaseMilli    int64        `json:"hpp_per_base_milli"`
	Version            int64        `json:"version"`
	Items              []RecipeItem `json:"items"`
}
type ProductUnitInput struct {
	UnitID                string  `json:"unit_id" binding:"required,uuid"`
	Barcode               *string `json:"barcode"`
	ConversionFactorMilli int64   `json:"conversion_factor_milli" binding:"required,gt=0"`
	SalePrice             int64   `json:"sale_price" binding:"gte=0"`
	SalePriceGeneral      int64   `json:"sale_price_general" binding:"gte=0"`
	SalePriceReseller     int64   `json:"sale_price_reseller" binding:"gte=0"`
	SalePriceAgent        int64   `json:"sale_price_agent" binding:"gte=0"`
	PurchasePrice         int64   `json:"purchase_price" binding:"gte=0"`
	IsDefaultSale         bool    `json:"is_default_sale"`
}
type PriceRuleInput struct {
	MinimumQuantityMilli int64      `json:"minimum_quantity_milli" binding:"required,gt=0"`
	Price                int64      `json:"price" binding:"gte=0"`
	EffectiveFrom        time.Time  `json:"effective_from"`
	EffectiveUntil       *time.Time `json:"effective_until"`
}
