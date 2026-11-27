package sales

import "time"

type ItemInput struct {
	ProductUnitID string `json:"product_unit_id" binding:"required,uuid"`
	QuantityMilli int64  `json:"quantity_milli" binding:"required,gt=0"`
	Discount      int64  `json:"discount" binding:"gte=0"`
	PriceTier     string `json:"price_tier" binding:"omitempty,oneof=general reseller agent"`
}
type PaymentInput struct {
	Method         string `json:"method" binding:"required,oneof=cash transfer qris debt other"`
	Amount         int64  `json:"amount" binding:"required,gt=0"`
	Reference      string `json:"reference"`
	TenderedAmount int64  `json:"tendered_amount" binding:"gte=0"`
	ChangeAmount   int64  `json:"change_amount" binding:"gte=0"`
}
type CreateInput struct {
	ID                  string         `json:"id" binding:"required,uuid"`
	DeviceSequence      int64          `json:"device_sequence" binding:"required,gt=0"`
	CustomerID          *string        `json:"customer_id"`
	ShiftID             *string        `json:"shift_id"`
	Items               []ItemInput    `json:"items" binding:"required,min=1,dive"`
	Payments            []PaymentInput `json:"payments" binding:"required,min=1,dive"`
	TransactionDiscount int64          `json:"transaction_discount" binding:"gte=0"`
	Rounding            int64          `json:"rounding"`
	Notes               string         `json:"notes"`
	DueDate             *time.Time     `json:"due_date"`
	BusinessAt          time.Time      `json:"business_at"`
	Approved            bool           `json:"-"`
	// PriceAt diisi server untuk penjualan offline; nol berarti harga sekarang.
	PriceAt time.Time `json:"-"`
	// Offline diisi server untuk transaksi dari sinkronisasi.
	Offline bool `json:"-"`
}
type Sale struct {
	ID                  string    `json:"id"`
	StoreID             string    `json:"store_id"`
	DeviceID            string    `json:"device_id"`
	ShiftID             *string   `json:"shift_id"`
	CashierID           string    `json:"cashier_id"`
	CustomerID          *string   `json:"customer_id"`
	Number              string    `json:"number"`
	DeviceSequence      int64     `json:"device_sequence"`
	Subtotal            int64     `json:"subtotal"`
	ItemDiscount        int64     `json:"item_discount"`
	TransactionDiscount int64     `json:"transaction_discount"`
	Rounding            int64     `json:"rounding"`
	Total               int64     `json:"total"`
	CostTotal           int64     `json:"cost_total"`
	Notes               string    `json:"notes"`
	Status              string    `json:"status"`
	BusinessAt          time.Time `json:"business_at"`
	CreatedAt           time.Time `json:"created_at"`
}
type SaleItem struct {
	ID                string `json:"id"`
	ProductID         string `json:"product_id"`
	ProductUnitID     string `json:"product_unit_id"`
	ProductName       string `json:"product_name"`
	UnitName          string `json:"unit_name"`
	QuantityMilli     int64  `json:"quantity_milli"`
	BaseQuantityMilli int64  `json:"base_quantity_milli"`
	UnitPrice         int64  `json:"unit_price"`
	Discount          int64  `json:"discount"`
	LineTotal         int64  `json:"line_total"`
	CostTotal         int64  `json:"cost_total"`
}
type Payment struct {
	ID             string    `json:"id"`
	Method         string    `json:"method"`
	Reference      string    `json:"reference"`
	Direction      string    `json:"direction"`
	Amount         int64     `json:"amount"`
	TenderedAmount int64     `json:"tendered_amount"`
	ChangeAmount   int64     `json:"change_amount"`
	PaidAt         time.Time `json:"paid_at"`
}
type Detail struct {
	Sale     Sale       `json:"sale"`
	Items    []SaleItem `json:"items"`
	Payments []Payment  `json:"payments"`
}
type ReturnItemInput struct {
	SaleItemID    string `json:"sale_item_id" binding:"required,uuid"`
	QuantityMilli int64  `json:"quantity_milli" binding:"required,gt=0"`
}
type ReturnInput struct {
	// ID dari klien membuat retur aman dikirim ulang.
	ID           string            `json:"id" binding:"omitempty,uuid"`
	Items        []ReturnItemInput `json:"items" binding:"required,min=1,dive"`
	Reason       string            `json:"reason" binding:"required,min=3,max=500"`
	RefundMethod string            `json:"refund_method" binding:"required,oneof=cash transfer qris debt other"`
	ShiftID      *string           `json:"shift_id"`
}
type VoidInput struct {
	Reason  string  `json:"reason" binding:"required,min=3,max=500"`
	ShiftID *string `json:"shift_id"`
}
