package catalog_test

import (
	"strings"

	"github.com/pos/backend/internal/testkit"
)

func lower(s string) string { return strings.ToLower(s) }

// makeHistory memberi produk satu mutasi stok sungguhan.
func makeHistory(owner *testkit.Client, p testkit.Product) {
	owner.Opening(p.ID, p.PU[0], "1", "1000")
}
