package testkit

import (
	"fmt"
	"sync/atomic"
)

var keySeq atomic.Int64

// Key menghasilkan header Idempotency-Key yang belum pernah dipakai.
func Key() string { return fmt.Sprintf("uji-key-%012d", keySeq.Add(1)) }

// Post mengirim POST dengan Idempotency-Key baru.
func (c *Client) Post(path string, body any) Response {
	return c.Do("POST", path, body, "Idempotency-Key", Key())
}

// InventoryVersion membaca versi stok produk.
func (c *Client) InventoryVersion(productID string) string {
	c.app.T.Helper()
	r := c.Do("GET", "/api/v1/inventory/"+productID, nil)
	if r.Status != 200 {
		c.app.T.Errorf("inventory: %d %s", r.Status, r.Body)
	}
	return r.Str("data", "version")
}

// StockOf returns the base_qty string for the given product.
func (c *Client) StockOf(productID string) string {
	c.app.T.Helper()
	r := c.Do("GET", "/api/v1/inventory/"+productID, nil)
	if r.Status != 200 {
		c.app.T.Fatalf("StockOf: %d %s", r.Status, r.Body)
	}
	return r.Str("data", "base_qty")
}

// Opening mengisi stok awal satu unit.
func (c *Client) Opening(productID, productUnitID, quantity, cost string) {
	c.app.T.Helper()
	r := c.Post("/api/v1/inventory/openings", JSON{"reason": "stok awal", "items": []JSON{{
		"product_unit_id": productUnitID, "quantity": quantity, "acquisition_cost_rp": cost,
		"expected_inventory_version": c.InventoryVersion(productID)}}})
	if r.Status != 201 {
		c.app.T.Fatalf("opening: %d %s", r.Status, r.Body)
	}
}
