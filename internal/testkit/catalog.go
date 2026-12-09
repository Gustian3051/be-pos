package testkit

import (
	"fmt"
	"sync/atomic"
)

var seq atomic.Int64

// JSON adalah singkatan untuk body request.
type JSON = map[string]any

// Create mengirim POST dan gagal bila bukan 201; mengembalikan data.id.
func (c *Client) Create(path string, body any) string {
	c.app.T.Helper()
	r := c.Do("POST", path, body)
	if r.Status != 201 {
		c.app.T.Fatalf("POST %s: %d %s", path, r.Status, r.Body)
	}
	return r.Str("data", "id")
}

func (c *Client) Category(class string) string {
	c.app.T.Helper()
	return c.Create("/api/v1/categories", JSON{"name": fmt.Sprintf("Kategori %d", seq.Add(1)), "regulatory_class": class})
}

func (c *Client) Unit(dimension string) string {
	c.app.T.Helper()
	n := seq.Add(1)
	return c.Create("/api/v1/units", JSON{"name": fmt.Sprintf("Unit %d", n), "symbol": fmt.Sprintf("u%d", n), "dimension": dimension})
}

// Product adalah hasil pembuatan produk uji. Units dan PU berindeks sama:
// 0 = base, berikutnya makin besar.
type Product struct {
	ID       string
	Category string
	Units    []string // id unit master
	PU       []string // id product_unit
	Body     JSON     // payload yang dipakai membuatnya
}

// ProductSpec membuat payload produk: faktor, harga ("" = tanpa harga), mode.
func (c *Client) ProductSpec(mode, class, dimension string, factors []string, prices []string) (JSON, []string, string) {
	c.app.T.Helper()
	category := c.Category(class)
	var unitIDs []string
	var units, edges []JSON
	for i, factor := range factors {
		unitIDs = append(unitIDs, c.Unit(dimension))
		u := JSON{"unit_id": unitIDs[i], "factor": factor, "quantity_step": "1",
			"is_sellable": true, "is_purchasable": true, "is_active": true, "barcodes": []string{}}
		if prices[i] != "" {
			u["selling_price_rp"] = prices[i]
		}
		units = append(units, u)
		if mode == "PACKAGED" && i > 0 {
			var parent, child int
			fmt.Sscan(factor, &parent)
			fmt.Sscan(factors[i-1], &child)
			edges = append(edges, JSON{"parent_unit_id": unitIDs[i], "child_unit_id": unitIDs[i-1], "child_count": fmt.Sprint(parent / child)})
		}
	}
	if edges == nil {
		edges = []JSON{}
	}
	return JSON{
		"sku": fmt.Sprintf("SKU-%d", seq.Add(1)), "name": fmt.Sprintf("Produk %d", seq.Add(1)),
		"category_id": category, "base_unit_id": unitIDs[0], "inventory_mode": mode,
		"minimum_base_qty": "0", "is_active": true, "units": units, "packaging_edges": edges,
	}, unitIDs, category
}

func (c *Client) CreateProduct(body JSON, unitIDs []string, category string) Product {
	c.app.T.Helper()
	r := c.Do("POST", "/api/v1/products", body)
	if r.Status != 201 {
		c.app.T.Fatalf("produk: %d %s", r.Status, r.Body)
	}
	p := Product{ID: r.Str("data", "id"), Category: category, Units: unitIDs, Body: body, PU: make([]string, len(unitIDs))}
	for i := 0; i < r.Len("data", "units"); i++ {
		for j, id := range unitIDs {
			if r.Str("data", "units", i, "unit_id") == id {
				p.PU[j] = r.Str("data", "units", i, "id")
			}
		}
	}
	return p
}

// Coffee: sachet 2000, renceng(10) 18000, dus(100) 165000, PACKAGED.
func (c *Client) Coffee() Product {
	c.app.T.Helper()
	body, units, cat := c.ProductSpec("PACKAGED", "GENERAL", "COUNT", []string{"1", "10", "100"}, []string{"2000", "18000", "165000"})
	return c.CreateProduct(body, units, cat)
}

// Rice: base gram, kg (1000) Rp15000, POOL dengan step kg 0.25.
func (c *Client) Rice() Product {
	c.app.T.Helper()
	body, units, cat := c.ProductSpec("POOL", "GENERAL", "MASS", []string{"1", "1000"}, []string{"15", "15000"})
	body["units"].([]JSON)[1]["quantity_step"] = "0.25"
	return c.CreateProduct(body, units, cat)
}

// RecipeProduct: base ml, dl (100) RECIPE dengan harga 5000/ml dan tidak bisa dibeli.
func (c *Client) RecipeProduct() Product {
	c.app.T.Helper()
	body, units, cat := c.ProductSpec("RECIPE", "GENERAL", "VOLUME", []string{"1", "100"}, []string{"5000", ""})
	for i := range body["units"].([]JSON) {
		body["units"].([]JSON)[i]["is_purchasable"] = false
	}
	return c.CreateProduct(body, units, cat)
}

// PoolProduct: single base-unit POOL product in the given dimension with the given price.
func (c *Client) PoolProduct(dimension, price string) Product {
	c.app.T.Helper()
	body, units, cat := c.ProductSpec("POOL", "GENERAL", dimension, []string{"1"}, []string{price})
	return c.CreateProduct(body, units, cat)
}

// PutRecipe sets a single-line recipe on productID using the given ingredient unit and qty.
func (c *Client) PutRecipe(productID, ingredientUnitID, qty string) {
	c.app.T.Helper()
	r := c.Do("PUT", "/api/v1/products/"+productID+"/recipe", JSON{
		"lines": []JSON{
			{"ingredient_product_unit_id": ingredientUnitID, "qty_per_base_unit": qty},
		},
	})
	if r.Status != 200 {
		c.app.T.Fatalf("PutRecipe: %d %s", r.Status, r.Body)
	}
}
