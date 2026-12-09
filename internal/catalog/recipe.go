package catalog

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

// RecipeLine adalah satu baris resep yang sudah tersimpan.
type RecipeLine struct {
	ID                      uuid.UUID `json:"id"`
	ProductID               uuid.UUID `json:"product_id"`
	IngredientProductUnitID uuid.UUID `json:"ingredient_product_unit_id"`
	QtyPerBaseUnit          num.Qty   `json:"qty_per_base_unit"`
}

// RecipeLineInput adalah input satu baris resep dari klien.
type RecipeLineInput struct {
	IngredientProductUnitID uuid.UUID `json:"ingredient_product_unit_id"`
	QtyPerBaseUnit          num.Qty   `json:"qty_per_base_unit"`
}

// PutRecipeRequest adalah body PUT /products/:id/recipe.
type PutRecipeRequest struct {
	Lines []RecipeLineInput `json:"lines"`
}

// LoadRecipe membaca baris resep untuk productID. Mengembalikan slice kosong jika tidak ada.
func LoadRecipe(ctx context.Context, q db.Querier, productID uuid.UUID) ([]RecipeLine, error) {
	rows, err := q.Query(ctx, `SELECT id, product_id, ingredient_product_unit_id, qty_per_base_unit
		FROM product_recipe_lines WHERE product_id=$1 ORDER BY id`, productID)
	if err != nil {
		return nil, err
	}
	lines, err := pgx.CollectRows(rows, pgx.RowToStructByPos[RecipeLine])
	if err != nil {
		return nil, err
	}
	if lines == nil {
		lines = []RecipeLine{}
	}
	return lines, nil
}

// SaveRecipe menggantikan seluruh baris resep productID.
// Validasi: bahan harus unit aktif, bukan RECIPE/PACKAGED, bukan produk sendiri, qty > 0.
func SaveRecipe(ctx context.Context, tx pgx.Tx, productID uuid.UUID, lines []RecipeLineInput) error {
	for _, l := range lines {
		if !l.QtyPerBaseUnit.IsPositive() {
			return httpx.Invalid("qty_per_base_unit", "qty harus lebih dari 0")
		}
		var ingredientProductID uuid.UUID
		var ingredientMode string
		var ingredientActive bool
		err := tx.QueryRow(ctx, `SELECT p.id, p.inventory_mode, pu.is_active
			FROM product_units pu JOIN products p ON p.id=pu.product_id
			WHERE pu.id=$1`, l.IngredientProductUnitID).Scan(&ingredientProductID, &ingredientMode, &ingredientActive)
		if err == pgx.ErrNoRows {
			return httpx.Invalid("ingredient_product_unit_id", "unit produk tidak ditemukan")
		}
		if err != nil {
			return err
		}
		if !ingredientActive {
			return httpx.Unprocessable("INGREDIENT_INACTIVE", "Bahan harus unit produk aktif.")
		}
		if ingredientProductID == productID {
			return httpx.Invalid("ingredient_product_unit_id", "produk tidak bisa jadi bahan sendiri")
		}
		if ingredientMode == "RECIPE" || ingredientMode == "PACKAGED" {
			return httpx.Unprocessable("INGREDIENT_MODE_INVALID", "Bahan tidak boleh bermode RECIPE atau PACKAGED.")
		}
	}

	if _, err := tx.Exec(ctx, `DELETE FROM product_recipe_lines WHERE product_id=$1`, productID); err != nil {
		return err
	}
	for _, l := range lines {
		if _, err := tx.Exec(ctx, `INSERT INTO product_recipe_lines(product_id, ingredient_product_unit_id, qty_per_base_unit)
			VALUES($1, $2, $3)`, productID, l.IngredientProductUnitID, l.QtyPerBaseUnit); err != nil {
			return err
		}
	}
	return nil
}

// @Summary  Baca resep produk
// @Tags     catalog
// @Produce  json
// @Param    id  path     string true "ID produk"
// @Success  200 {object} object{data=[]RecipeLine}
// @Failure  404 {object} httpx.ErrorEnvelope
// @Router   /api/v1/products/{id}/recipe [get]
func (h *handler) getRecipe(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	lines, err := LoadRecipe(c.Request.Context(), h.d.Pool, id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusOK, lines)
}

// @Summary     Simpan resep produk
// @Tags        catalog
// @Accept      json
// @Produce     json
// @Param       id   path     string         true "ID produk"
// @Param       body body     PutRecipeRequest true "Baris resep"
// @Success     200  {object} object{data=[]RecipeLine}
// @Failure     404  {object} httpx.ErrorEnvelope
// @Failure     422  {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/products/{id}/recipe [put]
func (h *handler) putRecipe(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in PutRecipeRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := auth.From(c)
	var saved []RecipeLine
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM products WHERE id=$1)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return httpx.NotFound()
		}
		if err := SaveRecipe(ctx, tx, id, in.Lines); err != nil {
			return err
		}
		var loadErr error
		saved, loadErr = LoadRecipe(ctx, tx, id)
		if loadErr != nil {
			return loadErr
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "product.recipe_update", EntityType: "product", EntityID: &id, After: saved})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusOK, saved)
}
