package testkit

import "fmt"

// Register membuat terminal baru (butuh klien OWNER).
func (c *Client) Register() string {
	c.app.T.Helper()
	n := seq.Add(1)
	return c.Create("/api/v1/registers", JSON{"code": fmt.Sprintf("T%d", n), "name": fmt.Sprintf("Terminal %d", n)})
}

// OpenShift membuka shift milik klien ini.
func (c *Client) OpenShift(registerID, openingCash string) string {
	c.app.T.Helper()
	r := c.Post("/api/v1/cashier/sessions", JSON{"register_id": registerID, "opening_cash_rp": openingCash})
	if r.Status != 201 {
		c.app.T.Fatalf("buka shift: %d %s", r.Status, r.Body)
	}
	return r.Str("data", "id")
}

// CloseShift menutup shift dengan kas aktual.
func (c *Client) CloseShift(sessionID, actual, note string) Response {
	return c.Post("/api/v1/cashier/sessions/"+sessionID+"/close", JSON{"actual_cash_rp": actual, "close_note": note})
}

func (c *Client) Supplier() string {
	c.app.T.Helper()
	return c.Create("/api/v1/suppliers", JSON{"name": fmt.Sprintf("Supplier %d", seq.Add(1))})
}
