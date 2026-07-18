package inventory

import "time"

type Balance struct {
	ProductID         string `json:"product_id"`
	SKU               string `json:"sku"`
	Name              string `json:"name"`
	Unit              string `json:"unit"`
	QuantityMilli     int64  `json:"quantity_milli"`
	MinimumStockMilli int64  `json:"minimum_stock_milli"`
	TrackBatch        bool   `json:"track_batch"`
}
type Movement struct {
	ID                string    `json:"id"`
	ProductID         string    `json:"product_id"`
	ProductUnitID     *string   `json:"product_unit_id"`
	UnitName          *string   `json:"unit_name"`
	UnitQuantityMilli *int64    `json:"unit_quantity_milli"`
	BatchID           *string   `json:"batch_id"`
	DeviceID          *string   `json:"device_id"`
	MovementType      string    `json:"movement_type"`
	QuantityMilli     int64     `json:"quantity_milli"`
	BalanceAfterMilli int64     `json:"balance_after_milli"`
	ReferenceType     string    `json:"reference_type"`
	ReferenceID       *string   `json:"reference_id"`
	Reason            string    `json:"reason"`
	OccurredAt        time.Time `json:"occurred_at"`
	CreatedBy         string    `json:"created_by"`
	CreatedAt         time.Time `json:"created_at"`
}
type AdjustmentInput struct {
	ID            string     `json:"id" binding:"required,uuid"`
	ProductID     string     `json:"product_id" binding:"required,uuid"`
	ProductUnitID string     `json:"product_unit_id" binding:"omitempty,uuid"`
	MovementType  string     `json:"movement_type" binding:"required,oneof=opening adjustment damage loss personal_use"`
	QuantityMilli int64      `json:"quantity_milli" binding:"required,ne=0"`
	Reason        string     `json:"reason" binding:"required,min=3,max=500"`
	OccurredAt    time.Time  `json:"occurred_at"`
	BatchNumber   string     `json:"batch_number"`
	ExpiresOn     *time.Time `json:"expires_on"`
}
type OpnameItemInput struct {
	ProductID             string `json:"product_id" binding:"required,uuid"`
	PhysicalQuantityMilli int64  `json:"physical_quantity_milli" binding:"gte=0"`
}
type OpnameInput struct {
	Notes string            `json:"notes"`
	Items []OpnameItemInput `json:"items" binding:"omitempty,dive"`
}
