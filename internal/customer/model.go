package customer

import "time"

type Customer struct {
	ID          string    `json:"id"`
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	Phone       string    `json:"phone"`
	Address     string    `json:"address"`
	CreditLimit int64     `json:"credit_limit"`
	Blocked     bool      `json:"blocked"`
	Status      string    `json:"status"`
	Version     int64     `json:"version"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}
type Input struct {
	Code        string `json:"code" binding:"required,max=32"`
	Name        string `json:"name" binding:"required,max=150"`
	Phone       string `json:"phone"`
	Address     string `json:"address"`
	CreditLimit int64  `json:"credit_limit" binding:"gte=0"`
	Blocked     bool   `json:"blocked"`
	Status      string `json:"status" binding:"omitempty,oneof=active inactive"`
	Version     int64  `json:"version"`
}
type Receivable struct {
	ID             string     `json:"id"`
	CustomerID     string     `json:"customer_id"`
	CustomerName   string     `json:"customer_name"`
	SaleID         string     `json:"sale_id"`
	SaleNumber     string     `json:"sale_number"`
	OriginalAmount int64      `json:"original_amount"`
	PaidAmount     int64      `json:"paid_amount"`
	Balance        int64      `json:"balance"`
	DueDate        *time.Time `json:"due_date"`
	Status         string     `json:"status"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}
type PaymentInput struct {
	Amount    int64   `json:"amount" binding:"required,gt=0"`
	Method    string  `json:"method" binding:"required,oneof=cash transfer qris other"`
	Reference string  `json:"reference"`
	ShiftID   *string `json:"shift_id"`
}
