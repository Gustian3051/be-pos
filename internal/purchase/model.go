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
	ID                    string     `json:"id"`
	SupplierID            string     `json:"supplier_id"`
	SupplierName          string     `json:"supplier_name,omitempty"`
	Number                string     `json:"number"`
	InvoiceNumber         string     `json:"invoice_number"`
	Subtotal              int64      `json:"subtotal"`
	Discount              int64      `json:"discount"`
	AdditionalCost        int64      `json:"additional_cost"`
	Total                 int64      `json:"total"`
	PaidAmount            int64      `json:"paid_amount"`
	Status                string     `json:"status"`
	PurchasedAt           time.Time  `json:"purchased_at"`
	ReceivedAt            *time.Time `json:"received_at"`
	DueDate               *time.Time `json:"due_date"`
	OrderedQuantityMilli  int64      `json:"ordered_quantity_milli"`
	ReceivedQuantityMilli int64      `json:"received_quantity_milli"`
	ReceiveNotes          string     `json:"receive_notes"`
	LastReceivedAt        *time.Time `json:"last_received_at"`
	CreatedAt             time.Time  `json:"created_at"`
}

type PurchaseItem struct {
	ID                    string     `json:"id"`
	PurchaseID            string     `json:"purchase_id"`
	ProductID             string     `json:"product_id"`
	ProductName           string     `json:"product_name"`
	ProductUnitID         string     `json:"product_unit_id"`
	UnitName              string     `json:"unit_name"`
	QuantityMilli         int64      `json:"quantity_milli"`
	BaseQuantityMilli     int64      `json:"base_quantity_milli"`
	ReceivedQuantityMilli int64      `json:"received_quantity_milli"`
	UnitCost              int64      `json:"unit_cost"`
	Discount              int64      `json:"discount"`
	LineTotal             int64      `json:"line_total"`
	BatchNumber           string     `json:"batch_number"`
	ExpiresOn             *time.Time `json:"expires_on"`
}

type PurchaseReceiptItem struct {
	ID                string `json:"id"`
	ReceiptID         string `json:"receipt_id"`
	PurchaseItemID    string `json:"purchase_item_id"`
	ProductID         string `json:"product_id"`
	ProductName       string `json:"product_name"`
	UnitName          string `json:"unit_name"`
	QuantityMilli     int64  `json:"quantity_milli"`
	BaseQuantityMilli int64  `json:"base_quantity_milli"`
	CostTotal         int64  `json:"cost_total"`
}

type PurchaseReceipt struct {
	ID             string                `json:"id"`
	PurchaseID     string                `json:"purchase_id"`
	Notes          string                `json:"notes"`
	ReceivedBy     string                `json:"received_by"`
	ReceivedByName string                `json:"received_by_name"`
	ReceivedAt     time.Time             `json:"received_at"`
	Items          []PurchaseReceiptItem `json:"items"`
}

type Detail struct {
	Purchase Purchase          `json:"purchase"`
	Items    []PurchaseItem    `json:"items"`
	Receipts []PurchaseReceipt `json:"receipts"`
}

type ReceiveItemInput struct {
	PurchaseItemID string `json:"purchase_item_id" binding:"required,uuid"`
	QuantityMilli  int64  `json:"quantity_milli" binding:"required,gt=0"`
}

type ReceiveInput struct {
	Items   []ReceiveItemInput `json:"items" binding:"required,min=1,dive"`
	DueDate *time.Time         `json:"due_date"`
	Notes   string             `json:"notes" binding:"max=500"`
}

type PayInput struct {
	Amount    int64   `json:"amount" binding:"required,gt=0"`
	Method    string  `json:"method" binding:"required,oneof=cash transfer qris other"`
	Reference string  `json:"reference"`
	ShiftID   *string `json:"shift_id"`
}

type ManualDebtInput struct {
	SupplierID      string     `json:"supplier_id" binding:"required,uuid"`
	Amount          int64      `json:"amount" binding:"required,gt=0"`
	DueDate         *time.Time `json:"due_date"`
	ReferenceNumber string     `json:"reference_number" binding:"max=128"`
	Description     string     `json:"description" binding:"required,min=3,max=500"`
}

type Payable struct {
	ID              string     `json:"id"`
	SupplierID      string     `json:"supplier_id"`
	SupplierName    string     `json:"supplier_name"`
	PurchaseID      *string    `json:"purchase_id"`
	PurchaseNumber  string     `json:"purchase_number"`
	OriginalAmount  int64      `json:"original_amount"`
	PaidAmount      int64      `json:"paid_amount"`
	Balance         int64      `json:"balance"`
	DueDate         *time.Time `json:"due_date"`
	Status          string     `json:"status"`
	Source          string     `json:"source"`
	ReferenceNumber string     `json:"reference_number"`
	Description     string     `json:"description"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type DebtPayment struct {
	ID        string    `json:"id"`
	Method    string    `json:"method"`
	Amount    int64     `json:"amount"`
	Reference string    `json:"reference"`
	Direction string    `json:"direction"`
	PaidAt    time.Time `json:"paid_at"`
	CreatedAt time.Time `json:"created_at"`
}

type SupplierReceivable struct {
	ID              string     `json:"id"`
	SupplierID      string     `json:"supplier_id"`
	SupplierName    string     `json:"supplier_name"`
	OriginalAmount  int64      `json:"original_amount"`
	PaidAmount      int64      `json:"paid_amount"`
	Balance         int64      `json:"balance"`
	DueDate         *time.Time `json:"due_date"`
	Status          string     `json:"status"`
	ReferenceNumber string     `json:"reference_number"`
	Description     string     `json:"description"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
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
