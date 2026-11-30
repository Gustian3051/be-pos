package purchasing

import (
	"context"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/cashier"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/idempotency"
	"github.com/pos/backend/internal/platform/num"
)

type CorrectionLineRequest struct {
	PurchaseItemID uuid.UUID  `json:"purchase_item_id"`
	NewCostRp      *num.Money `json:"new_cost_rp"`      // total baris yang benar
	ExpectedCostRp *num.Money `json:"expected_cost_rp"` // harga berlaku yang dilihat pengguna
}

type CorrectionPreviewRequest struct {
	Items []CorrectionLineRequest `json:"items"`
}

type CorrectionRequest struct {
	Reason           string                  `json:"reason"`
	Items            []CorrectionLineRequest `json:"items"`
	Settlement       string                  `json:"settlement"` // REGISTER atau EXTERNAL
	CashierSessionID *uuid.UUID              `json:"cashier_session_id"`
}

type CorrectionPreview struct {
	DeltaRp          num.Money  `json:"delta_rp"`
	InventoryDeltaRp *num.Money `json:"inventory_delta_rp,omitempty"`
	VarianceRp       *num.Money `json:"variance_rp,omitempty"`
}

type corrected struct {
	itemID         uuid.UUID
	source         *purchaseLine
	newCost        num.Money
	inventoryDelta num.Money
	move           *inventory.Movement
}

// plan membagi selisih tiap baris: porsi stok yang masih ada dari seluruh
// jumlah produk itu pada pembelian ini masuk nilai persediaan, sisanya selisih.
// states diubah; pemanggil memegang lock atau memakai salinan baca.
func plan(in []CorrectionLineRequest, bought map[uuid.UUID]*purchaseLine, states map[uuid.UUID]*inventory.State) (out []corrected, delta, inventoryDelta num.Money, err error) {
	boughtQty := map[uuid.UUID]decimal.Decimal{}
	for _, l := range bought {
		boughtQty[l.productID] = boughtQty[l.productID].Add(l.baseQty.Decimal)
	}
	seen := map[uuid.UUID]bool{}
	for i, l := range in {
		field := fmt.Sprintf("items[%d]", i)
		o, ok := bought[l.PurchaseItemID]
		switch {
		case !ok:
			return nil, 0, 0, httpx.Invalid(field+".purchase_item_id", "bukan baris pembelian ini")
		case seen[l.PurchaseItemID]:
			return nil, 0, 0, httpx.Invalid(field+".purchase_item_id", "baris ditulis dua kali")
		case l.NewCostRp == nil || l.ExpectedCostRp == nil:
			return nil, 0, 0, httpx.Invalid(field, "new_cost_rp dan expected_cost_rp wajib diisi")
		case o.returnedQty.IsPositive():
			return nil, 0, 0, httpx.Conflict("LINE_RETURNED", "Baris yang sudah diretur tidak bisa dikoreksi.")
		case *l.ExpectedCostRp != o.cost:
			return nil, 0, 0, errPurchaseChanged()
		case *l.NewCostRp == o.cost:
			return nil, 0, 0, httpx.Invalid(field+".new_cost_rp", "sama dengan harga berlaku")
		}
		seen[l.PurchaseItemID] = true

		state := states[o.productID]
		total := boughtQty[o.productID]
		remaining := decimal.Min(state.BaseQty.Decimal, total)
		lineDelta := *l.NewCostRp - o.cost
		part := num.Money(decimal.NewFromInt(int64(lineDelta)).Mul(remaining).DivRound(total, 0).IntPart())
		if part < -state.Value {
			part = -state.Value
		}
		x := corrected{itemID: uuid.New(), source: o, newCost: *l.NewCostRp, inventoryDelta: part}
		if part != 0 {
			move, err := state.Revalue("PURCHASE_CORRECTION", x.itemID, o.unitID, part)
			if err != nil {
				return nil, 0, 0, err
			}
			x.move = &move
		}
		delta += lineDelta
		inventoryDelta += part
		out = append(out, x)
	}
	return out, delta, inventoryDelta, nil
}

// @Summary  Hitung pembagian selisih sebelum koreksi harga diposting
// @Tags     purchasing
// @Accept   json
// @Produce  json
// @Param    id   path     string                   true "ID pembelian"
// @Param    body body     CorrectionPreviewRequest true "Baris"
// @Success  200  {object} object{data=CorrectionPreview}
// @Failure  409  {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/purchases/{id}/corrections/preview [post]
func (h *handler) previewCorrection(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in CorrectionPreviewRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	var out CorrectionPreview
	var inventoryDelta num.Money
	err = checkLineCount(len(in.Items))
	if err == nil {
		err = purchaseExists(ctx, h.d.Pool, id)
	}
	var bought map[uuid.UUID]*purchaseLine
	if err == nil {
		bought, err = purchaseLines(ctx, h.d.Pool, id)
	}
	if err == nil {
		var products []uuid.UUID
		for _, l := range bought {
			products = append(products, l.productID)
		}
		var states map[uuid.UUID]*inventory.State
		if states, err = inventory.Load(ctx, h.d.Pool, products); err == nil {
			_, out.DeltaRp, inventoryDelta, err = plan(in.Items, bought, states)
		}
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if auth.From(c).Has("reports.cost") {
		variance := out.DeltaRp - inventoryDelta
		out.InventoryDeltaRp, out.VarianceRp = &inventoryDelta, &variance
	}
	httpx.Data(c, http.StatusOK, out)
}

// @Summary     Koreksi harga beli tanpa memindahkan barang
// @Description Selisih uang lewat laci shift terbuka atau di luar laci. HPP penjualan lama tidak diubah.
// @Tags        purchasing
// @Accept      json
// @Produce     json
// @Param       id              path     string            true "ID pembelian"
// @Param       Idempotency-Key header   string            true "Key"
// @Param       body            body     CorrectionRequest true "Koreksi"
// @Success     201             {object} object{data=Correction}
// @Failure     409             {object} httpx.ErrorEnvelope
// @Failure     422             {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/purchases/{id}/corrections [post]
func (h *handler) postCorrection(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in CorrectionRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	actor := auth.From(c)
	request, err := idempotency.FromHTTP(c, actor.UserID, "purchase.correct", in)
	if err == nil {
		err = checkLineCount(len(in.Items))
	}
	var reason string
	if err == nil {
		reason, err = httpx.Text("reason", in.Reason, 500)
	}
	switch {
	case err != nil:
	case in.Settlement != "REGISTER" && in.Settlement != "EXTERNAL":
		err = httpx.Invalid("settlement", "REGISTER atau EXTERNAL")
	case (in.Settlement == "REGISTER") != (in.CashierSessionID != nil):
		err = httpx.Invalid("cashier_session_id", "wajib untuk laci, dan hanya untuk laci")
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	status, body, err := idempotency.Run(ctx, h.d.Pool, request, func(tx pgx.Tx) (idempotency.Result, error) {
		out, err := h.applyCorrection(ctx, tx, actor, id, reason, in)
		if err != nil {
			return idempotency.Result{}, err
		}
		return idempotency.Result{Status: http.StatusCreated, Body: out, ResourceID: &out.ID}, nil
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	idempotency.Write(c, status, body)
}

func (h *handler) applyCorrection(ctx context.Context, tx pgx.Tx, actor auth.Actor, purchaseID uuid.UUID, reason string, in CorrectionRequest) (Correction, error) {
	var none Correction
	states, bought, err := lockPurchase(ctx, tx, purchaseID, in.CashierSessionID)
	if err != nil {
		return none, err
	}
	lines, delta, inventoryDelta, err := plan(in.Items, bought, states)
	if err != nil {
		return none, err
	}
	if in.Settlement == "REGISTER" && delta > 0 {
		if err := cashier.RequireCash(ctx, tx, *in.CashierSessionID, delta); err != nil {
			return none, err
		}
	}
	var sequence int64
	if err := tx.QueryRow(ctx, `SELECT nextval('purchase_correction_number_seq')`).Scan(&sequence); err != nil {
		return none, err
	}
	id, number, now := uuid.New(), fmt.Sprintf("PC-%06d", sequence), h.d.Clock.Now()
	if _, err := tx.Exec(ctx, `INSERT INTO purchase_corrections(id,number,purchase_id,cashier_session_id,actor_id,actor_name_snapshot,
		reason,settlement,delta_rp,inventory_delta_rp,posted_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		id, number, purchaseID, in.CashierSessionID, actor.UserID, actor.DisplayName, reason, in.Settlement, delta, inventoryDelta, now); err != nil {
		return none, err
	}
	var moves []inventory.Movement
	for i, l := range lines {
		if _, err := tx.Exec(ctx, `INSERT INTO purchase_correction_items(id,correction_id,line_no,purchase_item_id,old_cost_rp,
			new_cost_rp,inventory_delta_rp,revision) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			l.itemID, id, i+1, in.Items[i].PurchaseItemID, l.source.cost, l.newCost, l.inventoryDelta, l.source.revision+1); err != nil {
			return none, err
		}
		if l.move != nil {
			moves = append(moves, *l.move)
		}
	}
	if in.Settlement == "REGISTER" && delta != 0 {
		direction, amount := "OUT", delta
		if delta < 0 {
			direction, amount = "IN", -delta
		}
		if err := cashier.Record(ctx, tx, cashier.Movement{SessionID: *in.CashierSessionID, SourceID: id, ActorID: actor.UserID,
			Direction: direction, SourceType: "PURCHASE_CORRECTION", Amount: amount}); err != nil {
			return none, err
		}
	}
	if len(moves) > 0 {
		if _, err := inventory.Save(ctx, tx, "PURCHASE_CORRECTION", id, states, moves); err != nil {
			return none, err
		}
	}
	if err := audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "purchase.correct", EntityType: "purchase",
		EntityID: &purchaseID, After: map[string]any{"number": number, "delta_rp": delta, "inventory_delta_rp": inventoryDelta}, Reason: reason}); err != nil {
		return none, err
	}
	all, err := loadCorrections(ctx, tx, purchaseID, actor.Has("reports.cost"))
	if err != nil {
		return none, err
	}
	for _, x := range all {
		if x.ID == id {
			return x, nil
		}
	}
	return none, fmt.Errorf("koreksi %s tidak terbaca", id)
}
