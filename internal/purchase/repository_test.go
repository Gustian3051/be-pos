package purchase

import "testing"

func TestPurchaseBaseQuantityRejectsRoundedToZero(t *testing.T) {
	if _, err := purchaseBaseQuantity(1, 1); err == nil {
		t.Fatal("expected sub-milli result to be rejected")
	}
}

func TestPurchaseLineRejectsOverflow(t *testing.T) {
	if _, err := purchaseLineTotal(9_223_372_036_854_775_000, 2, 0); err == nil {
		t.Fatal("expected overflow to be rejected")
	}
}

func TestWeightedAverageCost(t *testing.T) {
	value, err := weightedAverageCost(1_000, 10_000, 1_000, 20_000)
	if err != nil {
		t.Fatal(err)
	}
	if value != 15_000 {
		t.Fatalf("got %d want 15000", value)
	}
}

func TestCostPerBaseHandlesLargeLine(t *testing.T) {
	value, err := costPerBase(9_000_000_000_000_000, 1_000)
	if err != nil {
		t.Fatal(err)
	}
	if value != 9_000_000_000_000_000 {
		t.Fatalf("got %d", value)
	}
}

func TestProportionalAmountHandlesLargeValues(t *testing.T) {
	value, err := proportionalAmount(9_000_000_000_000_000, 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	if value != 6_000_000_000_000_000 {
		t.Fatalf("got %d", value)
	}
}
