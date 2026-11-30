package catalog

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

// productUnitPath membaca :id dan :unitId.
func productUnitPath(c *gin.Context) (productID, unitID uuid.UUID, err error) {
	if productID, err = httpx.ID(c, "id"); err != nil {
		return
	}
	unitID, err = httpx.ID(c, "unitId")
	return
}

type PriceRequest struct {
	SellingPriceRp num.Money `json:"selling_price_rp"`
	Reason         string    `json:"reason"`
}

type PriceResponse struct {
	ProductUnit
	// Hanya dikirim kepada pemegang reports.cost.
	BelowCostWarning *bool `json:"below_cost_warning,omitempty"`
}

// belowCost membandingkan harga dengan modal rata-rata (V/Q x faktor).
func belowCost(ctx context.Context, tx pgx.Tx, productID uuid.UUID, factor num.Qty, price num.Money) (bool, error) {
	var qty num.Qty
	var value num.Money
	if err := tx.QueryRow(ctx, `SELECT base_qty,value_rp FROM inventories WHERE product_id=$1`, productID).Scan(&qty, &value); err != nil {
		return false, err
	}
	if !qty.IsPositive() {
		return false, nil
	}
	cost := decimal.NewFromInt(int64(value)).Mul(factor.Decimal)
	return decimal.NewFromInt(int64(price)).Mul(qty.Decimal).LessThan(cost), nil
}

// @Summary     Set harga jual satu unit
// @Description If-Match memakai versi unit. Tidak mengaktifkan penjualan.
// @Tags        catalog
// @Accept      json
// @Produce     json
// @Param       id       path     string       true "ID produk"
// @Param       unitId   path     string       true "ID product_unit"
// @Param       If-Match header   string       true "Versi unit"
// @Param       body     body     PriceRequest true "Harga"
// @Success     200      {object} object{data=PriceResponse}
// @Failure     412      {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/products/{id}/units/{unitId}/price [patch]
func (h *handler) patchPrice(c *gin.Context) {
	productID, unitID, err := productUnitPath(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	version, err := httpx.IfMatch(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in PriceRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	reason, err := httpx.Text("reason", in.Reason, 500)
	if err == nil && in.SellingPriceRp <= 0 {
		err = httpx.Invalid("selling_price_rp", "harga harus lebih dari 0")
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := auth.From(c)
	var out PriceResponse
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM products WHERE id=$1 FOR UPDATE`, productID); err != nil {
			return err
		}
		var old *num.Money
		var current, priceVersion int64
		var factor num.Qty
		err := tx.QueryRow(ctx, `SELECT selling_price_rp,version,price_version,factor FROM product_units WHERE id=$1 AND product_id=$2`,
			unitID, productID).Scan(&old, &current, &priceVersion, &factor)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound()
		}
		if err != nil {
			return err
		}
		if current != version {
			return httpx.VersionMismatch()
		}
		priceVersion++
		if _, err := tx.Exec(ctx, `UPDATE product_units SET selling_price_rp=$2,price_version=$3,version=version+1 WHERE id=$1`,
			unitID, in.SellingPriceRp, priceVersion); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO product_price_history(product_unit_id,price_version,old_price_rp,new_price_rp,changed_by,changed_at,reason)
			VALUES($1,$2,$3,$4,$5,$6,$7)`, unitID, priceVersion, old, in.SellingPriceRp, actor.UserID, h.d.Clock.Now(), reason); err != nil {
			return err
		}
		product, err := loadProduct(ctx, tx, productID)
		if err != nil {
			return err
		}
		for _, u := range product.Units {
			if u.ID == unitID {
				out.ProductUnit = u
			}
		}
		if actor.Has("reports.cost") {
			warning, err := belowCost(ctx, tx, productID, factor, in.SellingPriceRp)
			if err != nil {
				return err
			}
			out.BelowCostWarning = &warning
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "product.price", EntityType: "product_unit", EntityID: &unitID,
			Before: map[string]any{"selling_price_rp": old}, After: map[string]any{"selling_price_rp": in.SellingPriceRp}, Reason: reason})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.SetETag(c, out.Version)
	httpx.Data(c, http.StatusOK, out)
}

type PriceHistory struct {
	PriceVersion int64      `json:"price_version,string"`
	OldPriceRp   *num.Money `json:"old_price_rp"`
	NewPriceRp   *num.Money `json:"new_price_rp"`
	ChangedBy    uuid.UUID  `json:"changed_by"`
	ChangedAt    time.Time  `json:"changed_at"`
	Reason       string     `json:"reason"`
}

func requireUnit(ctx context.Context, q db.Querier, productID, unitID uuid.UUID) error {
	var ok bool
	if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM product_units WHERE id=$1 AND product_id=$2)`, unitID, productID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return httpx.NotFound()
	}
	return nil
}

// @Summary  Histori harga satu unit, terbaru dulu
// @Tags     catalog
// @Produce  json
// @Param    id     path     string true "ID produk"
// @Param    unitId path     string true "ID product_unit"
// @Success  200    {object} object{data=[]PriceHistory}
// @Router   /api/v1/products/{id}/units/{unitId}/price-history [get]
func (h *handler) priceHistory(c *gin.Context) {
	productID, unitID, err := productUnitPath(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	if err := requireUnit(ctx, h.d.Pool, productID, unitID); err != nil {
		httpx.Fail(c, err)
		return
	}
	rows, err := h.d.Pool.Query(ctx, `SELECT price_version,old_price_rp,new_price_rp,changed_by,changed_at,reason
		FROM product_price_history WHERE product_unit_id=$1 ORDER BY price_version DESC LIMIT 100`, unitID)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	history, err := pgx.CollectRows(rows, pgx.RowToStructByPos[PriceHistory])
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusOK, history)
}
