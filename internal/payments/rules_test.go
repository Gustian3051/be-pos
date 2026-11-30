package payments_test

import (
	"errors"
	"testing"

	"github.com/pos/backend/internal/payments"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

func money(v int64) *num.Money { m := num.Money(v); return &m }

func cash(amount int64, tendered int64) payments.Input {
	return payments.Input{Method: "CASH", Amount: num.Money(amount), Tendered: money(tendered)}
}

func mismatch(err error) bool {
	var e *httpx.Error
	return errors.As(err, &e) && e.Code == "PAYMENT_MISMATCH" && e.Status == 422
}

func TestValidateSale(t *testing.T) {
	got, err := payments.ValidateSale(207000, []payments.Input{cash(207000, 210000)})
	if err != nil || *got[0].Change != 3000 || got[0].Verification != "MANUAL" {
		t.Fatalf("%+v %v", got, err)
	}
	mixed := []payments.Input{cash(7000, 10000), {Method: "QRIS", Amount: 100000, ExternalReference: "q1"},
		{Method: "TRANSFER", Amount: 100000, ExternalReference: "t1"}}
	got, err = payments.ValidateSale(207000, mixed)
	if err != nil || *got[0].Change != 3000 || got[1].Change != nil {
		t.Fatalf("campuran: %+v %v", got, err)
	}
	bad := map[string][]payments.Input{
		"kosong":              {},
		"kurang":              {cash(200000, 200000)},
		"lebih":               {cash(208000, 208000)},
		"dua tunai":           {cash(100000, 100000), cash(107000, 107000)},
		"tendered kurang":     {cash(207000, 200000)},
		"tanpa tendered":      {{Method: "CASH", Amount: 207000}},
		"non tunai tanpa ref": {{Method: "QRIS", Amount: 207000}},
		"non tunai tendered":  {{Method: "QRIS", Amount: 207000, ExternalReference: "x", Tendered: money(207000)}},
		"metode asing":        {{Method: "CARD", Amount: 207000, ExternalReference: "x"}},
		"nol":                 {cash(207000, 207000), {Method: "QRIS", Amount: 0, ExternalReference: "x"}},
		"sumber kas di sale":  {{Method: "CASH", Amount: 207000, Tendered: money(207000), CashSource: "REGISTER"}},
		"overflow":            {{Method: "QRIS", Amount: 9223372036854775807, ExternalReference: "x"}, {Method: "QRIS", Amount: 9223372036854775807, ExternalReference: "y"}},
	}
	for name, in := range bad {
		if _, err := payments.ValidateSale(207000, in); !mismatch(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestValidatePurchase(t *testing.T) {
	ok := []payments.Input{{Method: "CASH", Amount: 100, CashSource: "REGISTER"}, {Method: "CASH", Amount: 50, CashSource: "EXTERNAL"},
		{Method: "TRANSFER", Amount: 50, ExternalReference: "t"}}
	if got, err := payments.ValidatePurchase(200, ok); err != nil || got[0].Change != nil {
		t.Fatalf("%v", err)
	}
	for name, in := range map[string][]payments.Input{
		"tunai tanpa sumber": {{Method: "CASH", Amount: 200}},
		"sumber asing":       {{Method: "CASH", Amount: 200, CashSource: "LACI"}},
		"tendered":           {{Method: "CASH", Amount: 200, CashSource: "REGISTER", Tendered: money(200)}},
		"non tunai sumber":   {{Method: "QRIS", Amount: 200, ExternalReference: "x", CashSource: "EXTERNAL"}},
		"dua register":       {{Method: "CASH", Amount: 100, CashSource: "REGISTER"}, {Method: "CASH", Amount: 100, CashSource: "REGISTER"}},
		"tidak pas":          {{Method: "CASH", Amount: 199, CashSource: "EXTERNAL"}},
	} {
		if _, err := payments.ValidatePurchase(200, in); !mismatch(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
