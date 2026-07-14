package catalog

import "time"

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
	ID                string    `json:"id"`
	CategoryID        *string   `json:"category_id"`
	PrimarySupplierID *string   `json:"primary_supplier_id"`
	BaseUnitID        string    `json:"base_unit_id"`
	SKU               string    `json:"sku"`
	Barcode           *string   `json:"barcode"`
	Name              string    `json:"name"`
	Brand             string    `json:"brand"`
	MinimumStockMilli int64     `json:"minimum_stock_milli"`
	TrackBatch        bool      `json:"track_batch"`
	Status            string    `json:"status"`
	Version           int64     `json:"version"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}
type ProductUnit struct {
	ID                    string `json:"id"`
	ProductID             string `json:"product_id"`
	UnitID                string `json:"unit_id"`
	UnitCode              string `json:"unit_code"`
	UnitName              string `json:"unit_name"`
	ConversionFactorMilli int64  `json:"conversion_factor_milli"`
	SalePrice             int64  `json:"sale_price"`
	PurchasePrice         int64  `json:"purchase_price"`
	IsDefaultSale         bool   `json:"is_default_sale"`
	Version               int64  `json:"version"`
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
	CategoryID        *string `json:"category_id"`
	PrimarySupplierID *string `json:"primary_supplier_id"`
	BaseUnitID        string  `json:"base_unit_id" binding:"required,uuid"`
	SKU               string  `json:"sku" binding:"required,max=64"`
	Barcode           *string `json:"barcode"`
	Name              string  `json:"name" binding:"required,max=180"`
	Brand             string  `json:"brand"`
	MinimumStockMilli int64   `json:"minimum_stock_milli"`
	TrackBatch        bool    `json:"track_batch"`
}
type ProductUnitInput struct {
	UnitID                string `json:"unit_id" binding:"required,uuid"`
	ConversionFactorMilli int64  `json:"conversion_factor_milli" binding:"required,gt=0"`
	SalePrice             int64  `json:"sale_price" binding:"gte=0"`
	PurchasePrice         int64  `json:"purchase_price" binding:"gte=0"`
	IsDefaultSale         bool   `json:"is_default_sale"`
}
type PriceRuleInput struct {
	MinimumQuantityMilli int64      `json:"minimum_quantity_milli" binding:"required,gt=0"`
	Price                int64      `json:"price" binding:"gte=0"`
	EffectiveFrom        time.Time  `json:"effective_from"`
	EffectiveUntil       *time.Time `json:"effective_until"`
}
