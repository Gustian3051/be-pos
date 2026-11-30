package testkit

// Shop adalah toko uji: pemilik, satu kasir dengan shift terbuka.
type Shop struct {
	App     *App
	Owner   *Client
	Cashier *Client
	Shift   string
}

// NewShop menyiapkan toko dengan modal laci 200000.
func NewShop(app *App) Shop {
	owner, cashier := app.As("OWNER"), app.As("CASHIER")
	return Shop{App: app, Owner: owner, Cashier: cashier, Shift: cashier.OpenShift(owner.Register(), "200000")}
}

// Line adalah satu baris keranjang: product_unit_id dan jumlah.
type Line struct{ Unit, Qty string }

func (s Shop) Quote(lines ...Line) Response {
	items := make([]JSON, len(lines))
	for i, l := range lines {
		items[i] = JSON{"product_unit_id": l.Unit, "quantity": l.Qty}
	}
	return s.Cashier.Do("POST", "/api/v1/sales/quote", JSON{"cashier_session_id": s.Shift, "items": items})
}

// CheckoutBody mengubah hasil quote menjadi body checkout dengan tunai pas.
func (s Shop) CheckoutBody(quote Response) JSON {
	s.App.T.Helper()
	if quote.Status != 200 {
		s.App.T.Fatalf("quote: %d %s", quote.Status, quote.Body)
	}
	var items []JSON
	for i := 0; i < quote.Len("data", "items"); i++ {
		items = append(items, JSON{
			"product_unit_id":            quote.Str("data", "items", i, "product_unit_id"),
			"quantity":                   quote.Str("data", "items", i, "quantity"),
			"expected_unit_price_rp":     quote.Str("data", "items", i, "unit_price_rp"),
			"expected_price_version":     quote.Str("data", "items", i, "price_version"),
			"expected_inventory_version": quote.Str("data", "items", i, "inventory_version"),
		})
	}
	total := quote.Str("data", "total_rp")
	plan := quote.Get("data", "unpack_plan")
	return JSON{
		"cashier_session_id": s.Shift, "items": items,
		"unpack_plan": plan, "unpack_confirmed": quote.Len("data", "unpack_plan") > 0,
		"expected_total_rp": total, "expected_policy_version": quote.Str("data", "policy_version"),
		"eligibility_confirmed": nil,
		"payments":              []JSON{{"method": "CASH", "amount_rp": total, "tendered_rp": total}},
	}
}

// Sell melakukan quote lalu checkout.
func (s Shop) Sell(lines ...Line) Response {
	s.App.T.Helper()
	return s.Cashier.Post("/api/v1/sales", s.CheckoutBody(s.Quote(lines...)))
}
