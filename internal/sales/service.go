package sales

import (
	"errors"
	"math"
)

var ErrInvalidSale = errors.New("invalid sale")
var ErrInsufficientStock = errors.New("insufficient stock")
var ErrPaymentMismatch = errors.New("payment mismatch")
var ErrApprovalRequired = errors.New("approval required")
var ErrConflict = errors.New("conflict")
var ErrInvalidReference = errors.New("customer or shift does not belong to this store")
var ErrDebtHasPayments = errors.New("debt already has payments")
var ErrShiftRequired = errors.New("cash payment requires active shift")

func CalculateBaseQuantity(quantityMilli, conversionFactorMilli int64) (int64, error) {
	if quantityMilli <= 0 || conversionFactorMilli <= 0 {
		return 0, ErrInvalidSale
	}
	if quantityMilli > math.MaxInt64/conversionFactorMilli {
		return 0, ErrInvalidSale
	}
	v := quantityMilli * conversionFactorMilli / 1000
	if v <= 0 {
		return 0, ErrInvalidSale
	}
	return v, nil
}
func CalculateLine(quantityMilli, unitPrice, discount int64) (int64, error) {
	if quantityMilli <= 0 || unitPrice < 0 || discount < 0 {
		return 0, ErrInvalidSale
	}
	if unitPrice > 0 && quantityMilli > math.MaxInt64/unitPrice {
		return 0, ErrInvalidSale
	}
	gross := quantityMilli * unitPrice / 1000
	// Jumlah sekecil itu akan terjual gratis karena pembulatan.
	if unitPrice > 0 && gross == 0 {
		return 0, ErrInvalidSale
	}
	if discount > gross {
		return 0, ErrInvalidSale
	}
	return gross - discount, nil
}
func SumPayments(payments []PaymentInput) int64 {
	var total int64
	for _, p := range payments {
		// -1 tidak pernah sama dengan total yang sah.
		if p.Amount < 0 || p.Amount > maxPaymentAmount || total > maxPaymentAmount-p.Amount {
			return -1
		}
		total += p.Amount
	}
	return total
}
