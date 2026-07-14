package sales

import "errors"

var ErrInvalidSale = errors.New("invalid sale")
var ErrInsufficientStock = errors.New("insufficient stock")
var ErrPaymentMismatch = errors.New("payment mismatch")
var ErrApprovalRequired = errors.New("approval required")
var ErrConflict = errors.New("conflict")

func CalculateBaseQuantity(quantityMilli, conversionFactorMilli int64) (int64, error) {
	if quantityMilli <= 0 || conversionFactorMilli <= 0 {
		return 0, ErrInvalidSale
	}
	return quantityMilli * conversionFactorMilli / 1000, nil
}
func CalculateLine(quantityMilli, unitPrice, discount int64) (int64, error) {
	if quantityMilli <= 0 || unitPrice < 0 || discount < 0 {
		return 0, ErrInvalidSale
	}
	gross := quantityMilli * unitPrice / 1000
	if discount > gross {
		return 0, ErrInvalidSale
	}
	return gross - discount, nil
}
func SumPayments(payments []PaymentInput) int64 {
	var total int64
	for _, p := range payments {
		total += p.Amount
	}
	return total
}
