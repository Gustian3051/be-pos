package sales

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/catalog"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
	"github.com/pos/backend/internal/settings"
)

type QuoteRequest struct {
	CashierSessionID uuid.UUID  `json:"cashier_session_id"`
	Items            []CartLine `json:"items"`
	// Bila diisi, menggantikan rencana yang disarankan.
	UnpackPlan []inventory.UnpackStep `json:"unpack_plan"`
}

type QuoteItem struct {
	ProductUnitID    uuid.UUID `json:"product_unit_id"`
	Quantity         num.Qty   `json:"quantity"`
	Factor           num.Qty   `json:"factor"`
	BaseQty          num.Qty   `json:"base_qty"`
	UnitPriceRp      num.Money `json:"unit_price_rp"`
	PriceVersion     int64     `json:"price_version,string"`
	LineTotalRp      num.Money `json:"line_total_rp"`
	InventoryVersion int64     `json:"inventory_version,string"`
}

type Quote struct {
	Items                           []QuoteItem            `json:"items"`
	UnpackPlan                      []inventory.UnpackStep `json:"unpack_plan"`
	TotalRp                         num.Money              `json:"total_rp"`
	RequiresEligibilityConfirmation bool                   `json:"requires_eligibility_confirmation"`
	PolicyVersion                   int64                  `json:"policy_version,string"`
}

// checkShift untuk quote: tanpa lock, hanya memastikan shift milik sendiri terbuka.
func checkShift(ctx context.Context, q db.Querier, sessionID, userID uuid.UUID) error {
	var owner uuid.UUID
	var status string
	err := q.QueryRow(ctx, `SELECT user_id,status FROM cashier_sessions WHERE id=$1`, sessionID).Scan(&owner, &status)
	switch {
	case errors.Is(err, pgx.ErrNoRows) || (err == nil && owner != userID):
		return httpx.NotFound()
	case err != nil:
		return err
	case status != "OPEN":
		return httpx.Conflict("SHIFT_CLOSED", "Shift sudah ditutup.")
	}
	return nil
}

// quote membaca satu snapshot konsisten; tidak memesan stok.
func (h *handler) quote(ctx context.Context, actor auth.Actor, in QuoteRequest) (Quote, error) {
	var out Quote
	err := db.InTx(ctx, h.d.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := checkShift(ctx, tx, in.CashierSessionID, actor.UserID); err != nil {
			return err
		}
		policy, err := settings.ReadPolicy(ctx, tx)
		if err != nil {
			return err
		}
		units, err := catalog.UnitsByID(ctx, tx, unitIDs(in.Items))
		if err != nil {
			return err
		}
		products, err := productsOf(in.Items, units)
		if err != nil {
			return err
		}
		lines, total, confirm, err := price(policy, in.Items, units)
		if err != nil {
			return err
		}
		states, err := inventory.Load(ctx, tx, products)
		if err != nil {
			return err
		}
		// RECIPE products have no inventory; exclude them from the unpack plan.
		var planLines []pricedLine
		for _, l := range lines {
			if l.unit.InventoryMode != inventory.Recipe {
				planLines = append(planLines, l)
			}
		}
		plan, err := resolvePlan(ctx, tx, planLines, states, in.UnpackPlan)
		if err != nil {
			return err
		}
		out = Quote{UnpackPlan: plan, TotalRp: total, RequiresEligibilityConfirmation: confirm, PolicyVersion: policy.PolicyVersion}
		for _, l := range lines {
			out.Items = append(out.Items, QuoteItem{l.ProductUnitID, l.Quantity, l.unit.Factor, l.base,
				*l.unit.PriceRp, l.unit.PriceVersion, l.total, states[l.unit.ProductID].Version})
		}
		return nil
	})
	return out, err
}

// @Summary     Hitung harga dan rencana pembukaan kemasan
// @Description Hanya membaca; tidak memesan stok.
// @Tags        sales
// @Accept      json
// @Produce     json
// @Param       body body     QuoteRequest true "Keranjang"
// @Success     200  {object} object{data=Quote}
// @Failure     409  {object} httpx.ErrorEnvelope
// @Failure     422  {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/sales/quote [post]
func (h *handler) postQuote(c *gin.Context) {
	var in QuoteRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	if err := checkCartShape(in.Items); err != nil {
		httpx.Fail(c, err)
		return
	}
	out, err := h.quote(c.Request.Context(), auth.From(c), in)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusOK, out)
}
