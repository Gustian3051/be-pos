package cash

import "time"

type Shift struct {
	ID               string     `json:"id"`
	StoreID          string     `json:"store_id"`
	DeviceID         string     `json:"device_id"`
	OpenedBy         string     `json:"opened_by"`
	ClosedBy         *string    `json:"closed_by"`
	OpeningAmount    int64      `json:"opening_amount"`
	ExpectedAmount   *int64     `json:"expected_amount"`
	ActualAmount     *int64     `json:"actual_amount"`
	DifferenceAmount *int64     `json:"difference_amount"`
	Status           string     `json:"status"`
	OpenedAt         time.Time  `json:"opened_at"`
	ClosedAt         *time.Time `json:"closed_at"`
}
type OpenInput struct {
	OpeningAmount *int64 `json:"opening_amount" binding:"required,gte=0"`
}
type CloseInput struct {
	ActualAmount *int64 `json:"actual_amount" binding:"required,gte=0"`
	Notes        string `json:"notes"`
}
type MovementInput struct {
	ShiftID      *string `json:"shift_id"`
	MovementType string  `json:"movement_type" binding:"required,oneof=income expense capital owner_draw correction"`
	FundSource   string  `json:"fund_source" binding:"omitempty,oneof=cashier owner"`
	Direction    string  `json:"direction" binding:"required,oneof=in out"`
	Amount       int64   `json:"amount" binding:"required,gt=0"`
	Category     string  `json:"category" binding:"required,max=80"`
	Notes        string  `json:"notes" binding:"required,min=3"`
}
type Movement struct {
	ID           string    `json:"id"`
	ShiftID      *string   `json:"shift_id"`
	MovementType string    `json:"movement_type"`
	FundSource   string    `json:"fund_source"`
	Direction    string    `json:"direction"`
	Amount       int64     `json:"amount"`
	Category     string    `json:"category"`
	Notes        string    `json:"notes"`
	CreatedBy    string    `json:"created_by"`
	CreatedAt    time.Time `json:"created_at"`
}
