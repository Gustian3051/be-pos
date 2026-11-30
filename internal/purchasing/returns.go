package purchasing

import (
	"context"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/cashier"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/payments"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/idempotency"
	"github.com/pos/backend/internal/platform/num"
)

type ReturnLineRequest struct {
	PurchaseItemID uuid.UUID `json:"purchase_item_id"`
	Quantity       num.Qty   `json:"quantity"`
}

type ReturnPreviewRequest struct {
	Items []ReturnLineRequest `json:"items"`
}

type ReturnRequest struct {
	Reason           string              `json:"reason"`
	Items            []ReturnLineRequest `json:"items"`
	ExpectedRefundRp *num.Money          `json:"expected_refund_rp"`
	CashierSessionID *uuid.UUID          `json:"cashier_session_id"`
	Payments         []payments.Input    `json:"payments"`
}

type ReturnPreview struct {
	RefundRp num.Money    `json:"refund_rp"`
	Items    []ReturnLine `json:"items"`
}

func errPurchaseChanged() error {
	return httpx.Conflict("PURCHASE_CHANGED", "Pembelian ini sudah berubah. Muat ulang lalu coba lagi.")
}

func purchaseExists(ctx context.Context, q db.Querier, id uuid.UUID) error {
	var found bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM purchases WHERE id=$1)`, id).Scan(&found)
	if err == nil && !found {
		err = httpx.NotFound()
	}
	return err
}

func checkLineCount(n int) error {
	if n < 1 || n > maxLines {
		return httpx.Invalid("items", "jumlah baris 1 sampai 100")
	}
	return nil
}

type pricedReturn struct {
	ReturnLine
	source *purchaseLine
}

// priceReturn: uang kembali sebanding dengan harga berlaku, kumulatif per baris.
func priceReturn(in []ReturnLineRequest, bought map[uuid.UUID]*purchaseLine) (out []pricedReturn, refund num.Money, err error) {
	for i, l := range in {
		field := fmt.Sprintf("items[%d]", i)
		o, ok := bought[l.PurchaseItemID]
		if !ok {
			return nil, 0, httpx.Invalid(field+".purchase_item_id", "bukan baris pembelian ini")
		}
		if err := inventory.CheckStep(field+".quantity", l.Quantity, o.step); err != nil {
			return nil, 0, err
		}
		after := o.returnedQty.Add(l.Quantity.Decimal)
		if after.GreaterThan(o.quantity.Decimal) {
			return nil, 0, httpx.Invalid(field+".quantity", "melebihi sisa yang bisa diretur")
		}
		part := num.Portion(o.cost, o.returnedQty.Decimal, l.Quantity.Decimal, o.quantity.Decimal, o.returnedRefund)
		o.returnedQty = num.Qty{Decimal: after}
		o.returnedRefund += part
		refund += part
		out = append(out, pricedReturn{ReturnLine{PurchaseItemID: l.PurchaseItemID, ProductName: o.productName,
			UnitName: o.unitName, Quantity: l.Quantity, RefundRp: part}, o})
	}
	return out, refund, nil
}

// @Summary  Hitung uang kembali sebelum retur ke supplier diposting
// @Tags     purchasing
// @Accept   json
// @Produce  json
// @Param    id   path     string               true "ID pembelian"
// @Param    body body     ReturnPreviewRequest true "Baris"
// @Success  200  {object} object{data=ReturnPreview}
// @Failure  422  {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/purchases/{id}/returns/preview [post]
func (h *handler) previewReturn(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in ReturnPreviewRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	err = checkLineCount(len(in.Items))
	if err == nil {
		err = purchaseExists(ctx, h.d.Pool, id)
	}
	var bought map[uuid.UUID]*purchaseLine
	if err == nil {
		bought, err = purchaseLines(ctx, h.d.Pool, id)
	}
	var lines []pricedReturn
	var out ReturnPreview
	if err == nil {
		lines, out.RefundRp, err = priceReturn(in.Items, bought)
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	for _, l := range lines {
		out.Items = append(out.Items, l.ReturnLine)
	}
	httpx.Data(c, http.StatusOK, out)
}

// @Summary     Retur barang pembelian ke supplier
// @Description Stok keluar memakai HPP rata-rata; selisih dengan uang kembali masuk laporan.
// @Tags        purchasing
// @Accept      json
// @Produce     json
// @Param       id              path     string        true "ID pembelian"
// @Param       Idempotency-Key header   string        true "Key"
// @Param       body            body     ReturnRequest true "Retur"
// @Success     201             {object} object{data=Return}
// @Failure     409             {object} httpx.ErrorEnvelope
// @Failure     422             {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/purchases/{id}/returns [post]
func (h *handler) postReturn(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in ReturnRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	actor := auth.From(c)
	request, err := idempotency.FromHTTP(c, actor.UserID, "purchase.return", in)
	if err == nil {
		err = checkLineCount(len(in.Items))
	}
	var reason string
	if err == nil {
		reason, err = httpx.Text("reason", in.Reason, 500)
	}
	if err == nil && in.ExpectedRefundRp == nil {
		err = httpx.Invalid("expected_refund_rp", "wajib diisi")
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	status, body, err := idempotency.Run(ctx, h.d.Pool, request, func(tx pgx.Tx) (idempotency.Result, error) {
		out, err := h.applyReturn(ctx, tx, actor, id, reason, in)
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

// lockPurchase: shift, lalu produk dan stok semua baris pembelian. Lock produk
// membuat retur dan koreksi atas pembelian yang sama berjalan bergantian;
// jumlah sebelumnya baru dibaca sesudahnya.
func lockPurchase(ctx context.Context, tx pgx.Tx, id uuid.UUID, shift *uuid.UUID) (map[uuid.UUID]*inventory.State, map[uuid.UUID]*purchaseLine, error) {
	if err := purchaseExists(ctx, tx, id); err != nil {
		return nil, nil, err
	}
	if shift != nil {
		if _, err := cashier.LockAnyOpenSession(ctx, tx, *shift); err != nil {
			return nil, nil, err
		}
	}
	var productIDs []uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT array_agg(DISTINCT product_id) FROM purchase_items WHERE purchase_id=$1`, id).Scan(&productIDs); err != nil {
		return nil, nil, err
	}
	states, err := inventory.Lock(ctx, tx, productIDs)
	if err != nil {
		return nil, nil, err
	}
	lines, err := purchaseLines(ctx, tx, id)
	return states, lines, err
}

func (h *handler) applyReturn(ctx context.Context, tx pgx.Tx, actor auth.Actor, purchaseID uuid.UUID, reason string, in ReturnRequest) (Return, error) {
	var none Return
	states, bought, err := lockPurchase(ctx, tx, purchaseID, in.CashierSessionID)
	if err != nil {
		return none, err
	}
	lines, refund, err := priceReturn(in.Items, bought)
	if err != nil {
		return none, err
	}
	if refund != *in.ExpectedRefundRp {
		return none, errPurchaseChanged()
	}
	paid, err := payments.ValidateSupplierRefund(refund, in.Payments)
	if err != nil {
		return none, err
	}
	toDrawer := false
	for _, p := range paid {
		toDrawer = toDrawer || p.CashSource == "REGISTER"
	}
	switch {
	case toDrawer && in.CashierSessionID == nil:
		return none, httpx.Invalid("cashier_session_id", "wajib untuk kas laci")
	case !toDrawer && in.CashierSessionID != nil:
		return none, httpx.Invalid("cashier_session_id", "hanya untuk kas laci")
	}

	// Satu Issue per produk agar HPP dialokasikan kumulatif.
	itemIDs := make([]uuid.UUID, len(lines))
	issues := map[uuid.UUID][]inventory.IssueLine{}
	var order []uuid.UUID
	for i, l := range lines {
		itemIDs[i] = uuid.New()
		product := l.source.productID
		if _, seen := issues[product]; !seen {
			order = append(order, product)
		}
		issues[product] = append(issues[product], inventory.IssueLine{SourceItemID: itemIDs[i], ProductUnitID: l.source.unitID, Quantity: l.Quantity, LineNo: i + 1})
	}
	var moves []inventory.Movement
	values := map[uuid.UUID]num.Money{}
	for _, product := range order {
		issued, costs, err := states[product].Issue("PURCHASE_RETURN", issues[product])
		if err != nil {
			return none, err
		}
		moves = append(moves, issued...)
		for id, cost := range costs {
			values[id] = cost
		}
	}
	var stockValue num.Money
	for _, v := range values {
		stockValue += v
	}

	var sequence int64
	if err := tx.QueryRow(ctx, `SELECT nextval('purchase_return_number_seq')`).Scan(&sequence); err != nil {
		return none, err
	}
	id, number, now := uuid.New(), fmt.Sprintf("PR-%06d", sequence), h.d.Clock.Now()
	if _, err := tx.Exec(ctx, `INSERT INTO purchase_returns(id,number,purchase_id,cashier_session_id,actor_id,actor_name_snapshot,
		reason,refund_rp,stock_value_rp,posted_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		id, number, purchaseID, in.CashierSessionID, actor.UserID, actor.DisplayName, reason, refund, stockValue, now); err != nil {
		return none, err
	}
	for i, l := range lines {
		if _, err := tx.Exec(ctx, `INSERT INTO purchase_return_items(id,return_id,line_no,purchase_item_id,quantity,refund_rp,stock_value_rp)
			VALUES($1,$2,$3,$4,$5,$6,$7)`, itemIDs[i], id, i+1, l.PurchaseItemID, l.Quantity, l.RefundRp, values[itemIDs[i]]); err != nil {
			return none, err
		}
	}
	for _, p := range paid {
		paymentID := uuid.New()
		if _, err := tx.Exec(ctx, `INSERT INTO purchase_return_payments(id,return_id,method,amount_rp,cash_source,external_reference,recorded_at)
			VALUES($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,''),$7)`,
			paymentID, id, p.Method, p.Amount, p.CashSource, p.ExternalReference, now); err != nil {
			return none, err
		}
		if p.CashSource != "REGISTER" {
			continue
		}
		if err := cashier.Record(ctx, tx, cashier.Movement{SessionID: *in.CashierSessionID, SourceID: paymentID, ActorID: actor.UserID,
			Direction: "IN", SourceType: "PURCHASE_RETURN", Amount: p.Amount}); err != nil {
			return none, err
		}
	}
	if _, err := inventory.Save(ctx, tx, "PURCHASE_RETURN", id, states, moves); err != nil {
		return none, err
	}
	if err := audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "purchase.return", EntityType: "purchase",
		EntityID: &purchaseID, After: map[string]any{"number": number, "refund_rp": refund, "stock_value_rp": stockValue}, Reason: reason}); err != nil {
		return none, err
	}
	all, err := loadReturns(ctx, tx, purchaseID, actor.Has("reports.cost"))
	if err != nil {
		return none, err
	}
	for _, x := range all {
		if x.ID == id {
			return x, nil
		}
	}
	return none, fmt.Errorf("retur %s tidak terbaca", id)
}
