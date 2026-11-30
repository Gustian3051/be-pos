package num_test

import (
	"testing"

	"github.com/shopspring/decimal"

	"github.com/pos/backend/internal/platform/num"
)

func TestPortionSumsExactly(t *testing.T) {
	whole, done, already := decimal.NewFromInt(3), decimal.Zero, num.Money(0)
	for i, want := range []num.Money{3333, 3334, 3333} {
		got := num.Portion(10000, done, decimal.NewFromInt(1), whole, already)
		if got != want {
			t.Fatalf("langkah %d: %d, mau %d", i, got, want)
		}
		done, already = done.Add(decimal.NewFromInt(1)), already+got
	}
	if got := num.Portion(0, decimal.Zero, whole, whole, 0); got != 0 {
		t.Fatalf("nol: %d", got)
	}
}
