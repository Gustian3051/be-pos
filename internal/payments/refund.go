package payments

import "github.com/pos/backend/internal/platform/num"

// refund seperti validate, tetapi nilai nol berarti tanpa catatan uang.
func refund(total num.Money, in []Input, each func(Input, *Payment) error) ([]Payment, error) {
	if total == 0 {
		if len(in) != 0 {
			return nil, mismatch("nilai nol tidak boleh disertai pembayaran")
		}
		return []Payment{}, nil
	}
	return validate(total, in, func(p Input, out *Payment) error {
		if p.Tendered != nil {
			return mismatch("pengembalian tidak memakai uang diterima")
		}
		return each(p, out)
	})
}

// ValidateRefund: uang dikembalikan ke pembeli; tunai selalu dari laci.
func ValidateRefund(total num.Money, in []Input) ([]Payment, error) {
	cash := 0
	return refund(total, in, func(p Input, _ *Payment) error {
		if p.CashSource != "" {
			return mismatch("pengembalian ke pembeli tidak memakai sumber kas")
		}
		if p.Method == "CASH" {
			if cash++; cash > 1 {
				return mismatch("hanya satu pembayaran tunai")
			}
		}
		return nil
	})
}

// ValidateSupplierRefund: uang diterima dari supplier; tunai menyebut tujuannya.
func ValidateSupplierRefund(total num.Money, in []Input) ([]Payment, error) {
	sources := map[string]bool{}
	return refund(total, in, func(p Input, _ *Payment) error {
		if p.Method != "CASH" {
			return nil
		}
		if p.CashSource != "REGISTER" && p.CashSource != "EXTERNAL" {
			return mismatch("cash_source REGISTER atau EXTERNAL")
		}
		if sources[p.CashSource] {
			return mismatch("satu pembayaran tunai per sumber")
		}
		sources[p.CashSource] = true
		return nil
	})
}
