package catalog

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/compliance"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/settings"
)

var errImmutable = httpx.Conflict("UNIT_IMMUTABLE", "Susunan unit tidak bisa diubah setelah ada mutasi stok.")

// structureUnchanged memastikan hanya flag yang berbeda.
func structureUnchanged(before Product, in UnitConfigurationRequest) bool {
	if in.BaseUnitID != before.BaseUnitID || in.InventoryMode != before.InventoryMode ||
		len(in.Units) != len(before.Units) || len(in.PackagingEdges) != len(before.PackagingEdges) {
		return false
	}
	unitOf := map[uuid.UUID]uuid.UUID{} // product_unit -> unit master
	existing := map[uuid.UUID]ProductUnit{}
	for _, u := range before.Units {
		unitOf[u.ID], existing[u.UnitID] = u.UnitID, u
	}
	for _, u := range in.Units {
		old, ok := existing[u.UnitID]
		if !ok || !old.Factor.Equal(u.Factor.Decimal) || !old.QuantityStep.Equal(u.QuantityStep.Decimal) {
			return false
		}
	}
	edges := map[PackagingEdgeInput]bool{}
	for _, e := range before.PackagingEdges {
		edges[PackagingEdgeInput{unitOf[e.ParentProductUnitID], unitOf[e.ChildProductUnitID], e.ChildCount}] = true
	}
	for _, e := range in.PackagingEdges {
		if !edges[e] {
			return false
		}
	}
	return true
}

func updateUnit(ctx context.Context, tx pgx.Tx, actor auth.Actor, class string, old ProductUnit, in ProductUnitInput) error {
	if in.SellingPriceRp != nil && (old.SellingPriceRp == nil || *in.SellingPriceRp != *old.SellingPriceRp) {
		return httpx.Invalid("selling_price_rp", "ubah harga lewat endpoint harga")
	}
	if len(in.Barcodes) > 0 {
		return httpx.Invalid("barcodes", "kelola barcode lewat endpoint barcode")
	}
	code := old.RestrictedPackagingCode
	if in.RestrictedPackagingCode != nil && actor.Has("compliance.write") {
		var err error
		if code, err = normalizeCode(in.RestrictedPackagingCode); err != nil {
			return err
		}
	}
	if !compliance.Restricted(class) {
		code = nil
	}
	active := old.IsActive
	if in.IsActive != nil {
		active = *in.IsActive
	}
	if old.IsActive && !active {
		var stocked bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM inventory_buckets WHERE product_unit_id=$1 AND quantity > 0)`,
			old.ID).Scan(&stocked); err != nil {
			return err
		}
		if stocked {
			return httpx.Conflict("UNIT_IMMUTABLE", "Unit yang masih punya stok tidak bisa dinonaktifkan.")
		}
	}
	_, err := tx.Exec(ctx, `UPDATE product_units SET factor=$2,quantity_step=$3,is_sellable=$4,restricted_packaging_code=$5,
		is_purchasable=$6,is_active=$7,
		version = version + CASE WHEN (factor,quantity_step,is_sellable,restricted_packaging_code,is_purchasable,is_active)
			IS DISTINCT FROM ($2,$3,$4,$5,$6,$7) THEN 1 ELSE 0 END
		WHERE id=$1`, old.ID, in.Factor, in.QuantityStep, canSell(in.IsSellable, old.SellingPriceRp, class, code), code,
		in.IsPurchasable, active)
	return err
}

// @Summary     Ganti konfigurasi unit dan kemasan
// @Description Setelah ada mutasi stok hanya flag yang boleh berubah. Harga unit lama tidak diubah di sini.
// @Tags        catalog
// @Accept      json
// @Produce     json
// @Param       id       path     string                   true "ID"
// @Param       If-Match header   string                   true "Versi produk"
// @Param       body     body     UnitConfigurationRequest true "Konfigurasi"
// @Success     200      {object} object{data=Product}
// @Failure     409      {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/products/{id}/unit-configuration [put]
func (h *handler) putConfiguration(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	version, err := httpx.IfMatch(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in UnitConfigurationRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := auth.From(c)
	var out Product
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := settings.LockPolicy(ctx, tx, false); err != nil {
			return err
		}
		if err := lockProduct(ctx, tx, id, version); err != nil {
			return err
		}
		before, err := loadProduct(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := validateConfiguration(ctx, tx, in); err != nil {
			return err
		}
		if in.InventoryMode == "RECIPE" {
			for _, u := range in.Units {
				if u.IsPurchasable {
					return httpx.Invalid("is_purchasable", "unit produk RECIPE tidak bisa dibeli")
				}
			}
		}
		history, err := hasHistory(ctx, tx, id)
		if err != nil {
			return err
		}
		if in.InventoryMode != before.InventoryMode {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM stock_movements WHERE product_id=$1 LIMIT 1`, id).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return httpx.Conflict("MODE_LOCKED", "Mode inventori tidak bisa diubah setelah ada transaksi.")
			}
		}
		if history && !structureUnchanged(before, in) {
			return errImmutable
		}
		existing := map[uuid.UUID]ProductUnit{}
		for _, u := range before.Units {
			existing[u.UnitID] = u
		}
		if _, err := tx.Exec(ctx, `DELETE FROM packaging_edges WHERE product_id=$1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE products SET base_unit_id=$2,inventory_mode=$3,version=version+1 WHERE id=$1`,
			id, in.BaseUnitID, in.InventoryMode); err != nil {
			return err
		}
		units := map[uuid.UUID]uuid.UUID{}
		for _, u := range in.Units {
			if old, ok := existing[u.UnitID]; ok {
				if err := updateUnit(ctx, tx, actor, before.RegulatoryClass, old, u); err != nil {
					return err
				}
				units[u.UnitID] = old.ID
				continue
			}
			if units[u.UnitID], err = insertUnit(ctx, tx, h.d, actor, id, before.RegulatoryClass, u); err != nil {
				return err
			}
		}
		// Unit yang dibuang hanya mungkin sebelum ada mutasi stok.
		for unitID, old := range existing {
			if _, keep := units[unitID]; keep {
				continue
			}
			for _, sql := range []string{
				`DELETE FROM inventory_buckets WHERE product_unit_id=$1`,
				`DELETE FROM product_barcodes WHERE product_unit_id=$1`,
				`DELETE FROM product_price_history WHERE product_unit_id=$1`,
				`DELETE FROM product_units WHERE id=$1`,
			} {
				if _, err := tx.Exec(ctx, sql, old.ID); err != nil {
					return err
				}
			}
		}
		if err := insertEdges(ctx, tx, id, units, in.PackagingEdges); err != nil {
			return err
		}
		if out, err = loadProduct(ctx, tx, id); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "product.unit_configuration", EntityType: "product", EntityID: &id, Before: before, After: out})
	})
	h.respondProduct(c, http.StatusOK, out, err)
}
