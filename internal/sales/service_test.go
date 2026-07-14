package sales

import "testing"

func TestCalculateLine(t *testing.T) {
	v, e := CalculateLine(2500, 12000, 1000)
	if e != nil {
		t.Fatal(e)
	}
	if v != 29000 {
		t.Fatalf("got %d", v)
	}
}
func TestCalculateLineRejectsExcessDiscount(t *testing.T) {
	if _, e := CalculateLine(1000, 1000, 1001); e == nil {
		t.Fatal("expected error")
	}
}
func TestSumPayments(t *testing.T) {
	v := SumPayments([]PaymentInput{{Amount: 1000}, {Amount: 2500}})
	if v != 3500 {
		t.Fatalf("got %d", v)
	}
}
