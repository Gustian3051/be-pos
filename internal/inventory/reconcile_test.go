package inventory_test

import (
	"testing"

	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/testkit"
)

func checks(t *testing.T, a *testkit.App) map[string]int {
	t.Helper()
	mismatches, err := inventory.Reconcile(t.Context(), a.Pool)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, m := range mismatches {
		out[m.Check]++
	}
	return out
}

func TestReconcileDetectsCorruptionWithoutFixing(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	coffee, rice := owner.Coffee(), owner.Rice()
	owner.Opening(coffee.ID, coffee.PU[2], "5", "750000")
	owner.Opening(rice.ID, rice.PU[0], "3000", "37000")
	adjust(owner, coffee.PU[2], "OUT", "1", "", "2")
	if got := checks(t, a); len(got) != 0 {
		t.Fatalf("harus bersih: %v", got)
	}
	if _, err := a.Owner.Exec(t.Context(), `UPDATE inventories SET value_rp=value_rp+1 WHERE product_id=$1`, coffee.ID); err != nil {
		t.Fatal(err)
	}
	got := checks(t, a)
	if got["ledger_value"] != 1 || got["last_movement"] != 1 || got["ledger_qty"] != 0 {
		t.Fatalf("%v", got)
	}
	if _, err := a.Owner.Exec(t.Context(), `UPDATE inventories SET base_qty=base_qty-1 WHERE product_id=$1`, rice.ID); err != nil {
		t.Fatal(err)
	}
	if got := checks(t, a); got["ledger_qty"] != 1 {
		t.Fatalf("%v", got)
	}
	var value string
	if err := a.Owner.QueryRow(t.Context(), `SELECT value_rp::text FROM inventories WHERE product_id=$1`, coffee.ID).Scan(&value); err != nil || value != "600001" {
		t.Fatalf("rekonsiliasi mengubah data: %s %v", value, err)
	}
}
