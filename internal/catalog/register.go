package catalog

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/settings"
)

type handler struct{ d httpx.Deps }

// Register memasang route katalog di bawah rg yang sudah terautentikasi.
func Register(rg *gin.RouterGroup, d httpx.Deps) {
	h := &handler{d}
	read, write := auth.Require("catalog.read"), auth.Require("catalog.write")
	rg.GET("/categories", read, h.listCategories)
	rg.POST("/categories", write, h.createCategory)
	rg.PATCH("/categories/:id", write, h.patchCategory)
	rg.GET("/brands", read, h.listBrands)
	rg.POST("/brands", write, h.createBrand)
	rg.PATCH("/brands/:id", write, h.patchBrand)
	rg.GET("/units", read, h.listUnits)
	rg.POST("/units", write, h.createUnit)
	rg.PATCH("/units/:id", write, h.patchUnit)
	pricing := auth.Require("pricing.write")
	rg.GET("/products", read, h.listProducts)
	rg.GET("/products/lookup", read, h.lookup)
	rg.PATCH("/products/:id/units/:unitId/price", pricing, h.patchPrice)
	rg.GET("/products/:id/units/:unitId/price-history", pricing, h.priceHistory)
	rg.POST("/products/:id/units/:unitId/barcodes", write, h.addBarcode)
	rg.PATCH("/barcodes/:id", write, h.patchBarcode)
	rg.POST("/products", write, h.createProduct)
	rg.GET("/products/:id", read, h.getProduct)
	rg.PATCH("/products/:id", write, h.patchProduct)
	rg.PUT("/products/:id/unit-configuration", write, h.putConfiguration)
	rg.GET("/products/:id/recipe", read, h.getRecipe)
	rg.PUT("/products/:id/recipe", write, h.putRecipe)
}

// classificationLock mengunci kebijakan toko secara exclusive sebelum
// klasifikasi diubah, sehingga tidak lolos di tengah checkout.
func (h *handler) classificationLock(changing bool) func(context.Context, pgx.Tx) error {
	if !changing {
		return nil
	}
	return func(ctx context.Context, tx pgx.Tx) error {
		_, err := settings.LockPolicy(ctx, tx, true)
		return err
	}
}

func applyClassToProducts(ctx context.Context, tx pgx.Tx, categoryID uuid.UUID, class string) error {
	rows, err := tx.Query(ctx, `SELECT id FROM products WHERE category_id=$1 ORDER BY id FOR UPDATE`, categoryID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE products SET version=version+1 WHERE id=ANY($1)`, ids); err != nil {
		return err
	}
	return disableProhibited(ctx, tx, ids, class)
}

func unitInUse(ctx context.Context, tx pgx.Tx, unitID uuid.UUID) (bool, error) {
	var used bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM product_units WHERE unit_id=$1)`, unitID).Scan(&used)
	return used, err
}
