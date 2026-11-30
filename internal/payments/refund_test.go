package payments_test

import (
	"testing"

	"github.com/pos/backend/internal/payments"
)

func TestValidateRefund(t *testing.T) {
	cashOut := payments.Input{Method: "CASH", Amount: 18000}
	if got, err := payments.ValidateRefund(18000, []payments.Input{cashOut}); err != nil || len(got) != 1 {
		t.Fatalf("tunai: %+v %v", got, err)
	}
	for name, in := range map[string][]payments.Input{
		"jumlah beda":     {{Method: "CASH", Amount: 17000}},
		"dengan tendered": {{Method: "CASH", Amount: 18000, Tendered: money(20000)}},
		"dua tunai":       {{Method: "CASH", Amount: 9000}, {Method: "CASH", Amount: 9000}},
		"tanpa referensi": {{Method: "QRIS", Amount: 18000}},
		"dengan sumber":   {{Method: "CASH", Amount: 18000, CashSource: "REGISTER"}},
		"kosong":          {},
	} {
		if _, err := payments.ValidateRefund(18000, in); !mismatch(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got, err := payments.ValidateRefund(0, nil); err != nil || len(got) != 0 {
		t.Fatalf("nol tanpa uang: %+v %v", got, err)
	}
	if _, err := payments.ValidateRefund(0, []payments.Input{cashOut}); !mismatch(err) {
		t.Fatalf("nol dengan uang: %v", err)
	}

	supplier := []payments.Input{{Method: "CASH", Amount: 1000, CashSource: "REGISTER"}, {Method: "CASH", Amount: 500, CashSource: "EXTERNAL"}}
	if got, err := payments.ValidateSupplierRefund(1500, supplier); err != nil || len(got) != 2 {
		t.Fatalf("supplier: %+v %v", got, err)
	}
	if _, err := payments.ValidateSupplierRefund(1000, []payments.Input{{Method: "CASH", Amount: 1000}}); !mismatch(err) {
		t.Fatalf("tanpa sumber: %v", err)
	}
	if got, err := payments.ValidateSupplierRefund(0, nil); err != nil || len(got) != 0 {
		t.Fatalf("supplier nol: %+v %v", got, err)
	}
}
