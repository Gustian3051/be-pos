package catalog

import "testing"

func TestBaseQuantity(t *testing.T) {
	v, err := BaseQuantity(1500, 40000)
	if err != nil {
		t.Fatal(err)
	}
	if v != 60000 {
		t.Fatalf("got %d want 60000", v)
	}
}
func TestBaseQuantityRejectsInvalid(t *testing.T) {
	if _, err := BaseQuantity(0, 1000); err == nil {
		t.Fatal("expected error")
	}
}
