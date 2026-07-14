package purchase

import "time"

type Supplier struct {
	ID        string    `json:"id"`
	Code      string    `json:"code"`
	Name      string    `json:"name"`
	Phone     string    `json:"phone"`
	Address   string    `json:"address"`
	Status    string    `json:"status"`
	Version   int64     `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
type SupplierInput struct {
	Code    string `json:"code" binding:"required,max=32"`
	Name    string `json:"name" binding:"required,max=150"`
	Phone   string `json:"phone"`
	Address string `json:"address"`
	Status  string `json:"status" binding:"omitempty,oneof=active inactive"`
	Version int64  `json:"version"`
}
type ItemInput struct {
	ProductUnitID string     `json:"product_unit_id" binding:"required,uuid"`
	QuantityMilli int64      `json:"quantity_milli" binding:"required,gt=0"`
	UnitCost      int64      `json:"unit_cost" binding:"required,gt=0"`
	Discount      int64      `json:"discount" binding:"gte=0"`
	BatchNumber   string     `json:"batch_number"`
	ExpiresOn     *time.Time `json:"expires_on"`
}
type CreateInput struct {
	SupplierID       string      `json:"supplier_id" binding:"required,uuid"`
	InvoiceNumber    string      `json:"invoice_number"`
	Items            []ItemInput `json:"items" binding:"required,min=1,dive"`
	Discount         int64       `json:"discount" binding:"gte=0"`
	AdditionalCost   int64       `json:"additional_cost" binding:"gte=0"`
	PaidAmount       int64       `json:"paid_amount" binding:"gte=0"`
	PaymentMethod    string      `json:"payment_method" binding:"omitempty,oneof=cash transfer qris other"`
	PaymentReference string      `json:"payment_reference"`
	ShiftID          *string     `json:"shift_id"`
	DueDate          *time.Time  `json:"due_date"`
	PurchasedAt      time.Time   `json:"purchased_at"`
}
type Purchase struct {
	ID             string     `json:"id"`
	SupplierID     string     `json:"supplier_id"`
	Number         string     `json:"number"`
	InvoiceNumber  string     `json:"invoice_number"`
	Subtotal       int64      `json:"subtotal"`
	Discount       int64      `json:"discount"`
	AdditionalCost int64      `json:"additional_cost"`
	Total          int64      `json:"total"`
	PaidAmount     int64      `json:"paid_amount"`
	Status         string     `json:"status"`
	PurchasedAt    time.Time  `json:"purchased_at"`
	ReceivedAt     *time.Time `json:"received_at"`
	CreatedAt      time.Time  `json:"created_at"`
}
type PayInput struct {
	Amount    int64   `json:"amount" binding:"required,gt=0"`
	Method    string  `json:"method" binding:"required,oneof=cash transfer qris other"`
	Reference string  `json:"reference"`
	ShiftID   *string `json:"shift_id"`
}
type ReturnItemInput struct {
	PurchaseItemID string `json:"purchase_item_id" binding:"required,uuid"`
	QuantityMilli  int64  `json:"quantity_milli" binding:"required,gt=0"`
}
type ReturnInput struct {
	Items      []ReturnItemInput `json:"items" binding:"required,min=1,dive"`
	Reason     string            `json:"reason" binding:"required,min=3"`
	Settlement string            `json:"settlement" binding:"required,oneof=payable cash transfer"`
	ShiftID    *string           `json:"shift_id"`
}
