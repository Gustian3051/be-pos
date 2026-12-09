package testkit

// PoolProductWithStock creates a POOL product with one base unit and immediately
// sets an opening stock, returning the product for further use.
func (c *Client) PoolProductWithStock(dimension, price, stockQty, stockCost string) Product {
	c.app.T.Helper()
	p := c.PoolProduct(dimension, price)
	c.Opening(p.ID, p.PU[0], stockQty, stockCost)
	return p
}

// RecipeProductionSetup adalah hasil setup standar untuk tes modul produksi.
type RecipeProductionSetup struct {
	Ingredient Product // produk bahan baku (POOL VOLUME)
	Produced   Product // produk yang diproduksi (POOL COUNT, punya resep)
}

// RecipeProductionSetup membuat dua produk POOL dan memasang resep:
//   - Ingredient: produk POOL VOLUME (misalnya "susu") dengan 2000 stok awal (cost 20000).
//   - Produced: produk POOL COUNT (misalnya "kopi susu") dengan resep 150 unit bahan
//     per satu satuan dasar produk jadi.
func (c *Client) RecipeProductionSetup() RecipeProductionSetup {
	c.app.T.Helper()

	// Bahan: produk POOL dengan dimensi VOLUME (satuan dasar = ml).
	ingredient := c.PoolProduct("VOLUME", "10")
	// Stok awal: 2000 ml dengan total perolehan Rp 20.000.
	c.Opening(ingredient.ID, ingredient.PU[0], "2000", "20000")

	// Produk jadi: POOL COUNT.
	produced := c.PoolProduct("COUNT", "5000")
	// Resep: 150 ml bahan per 1 satuan dasar produk jadi.
	c.PutRecipe(produced.ID, ingredient.PU[0], "150")

	return RecipeProductionSetup{Ingredient: ingredient, Produced: produced}
}
