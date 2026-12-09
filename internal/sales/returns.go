package sales

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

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

const (
	sellable = "SELLABLE"
	damaged  = "DAMAGED"
)

type ReturnLineRequest struct {
	SaleItemID uuid.UUID `json:"sale_item_id"`
	Quantity   num.Qty   `json:"quantity"`
	Condition  string    `json:"condition"` // SELLABLE atau DAMAGED
}

type ReturnPreviewRequest struct {
	Items []ReturnLineRequest `json:"items"`
}

type SaleReturnRequest struct {
	Reason           string              `json:"reason"`
	Items            []ReturnLineRequest `json:"items"`
	ExpectedTotalRp  *num.Money          `json:"expected_total_rp"`
	CashierSessionID *uuid.UUID          `json:"cashier_session_id"`
	Payments         []payments.Input    `json:"payments"`
}

type ReturnLine struct {
	SaleItemID  uuid.UUID `json:"sale_item_id"`
	ProductName string    `json:"product_name"`
	UnitName    string    `json:"unit_name"`
	Quantity    num.Qty   `json:"quantity"`
	Condition   string    `json:"condition"`
	RefundRp    num.Money `json:"refund_rp"`
}

type ReturnPayment struct {
	Method            string    `json:"method"`
	AmountRp          num.Money `json:"amount_rp"`
	ExternalReference *string   `json:"external_reference"`
}

type SaleReturn struct {
	ID        uuid.UUID       `json:"id"`
	Number    string          `json:"number"`
	SaleID    uuid.UUID       `json:"sale_id"`
	PostedAt  time.Time       `json:"posted_at"`
	ActorName string          `json:"actor_name"`
	Reason    string          `json:"reason"`
	TotalRp   num.Money       `json:"total_rp"`
	Items     []ReturnLine    `json:"items"`
	Payments  []ReturnPayment `json:"payments"`
}

type ReturnPreview struct {
	TotalRp num.Money    `json:"total_rp"`
	Items   []ReturnLine `json:"items"`
}

// original adalah baris nota beserta yang sudah diretur sebelumnya.
type original struct {
	productID, unitID            uuid.UUID
	productName, unitName        string
	quantity, step, returnedQty  num.Qty
	total, cogs                  num.Money
	returnedRefund, returnedCogs num.Money
	inventoryMode                string
}

func originals(ctx context.Context, q db.Querier, saleID uuid.UUID) (map[uuid.UUID]*original, error) {
	rows, err := q.Query(ctx, `SELECT i.id,i.product_id,i.product_unit_id,i.product_name_snapshot,i.unit_name_snapshot,i.quantity,
		pu.quantity_step,coalesce(r.qty,0),i.line_total_rp,i.cogs_rp,coalesce(r.refund,0)::bigint,coalesce(r.cogs,0)::bigint,
		p.inventory_mode
		FROM sale_items i JOIN product_units pu ON pu.id=i.product_unit_id
		JOIN products p ON p.id=i.product_id
		LEFT JOIN LATERAL (SELECT sum(quantity) AS qty, sum(refund_rp) AS refund, sum(cogs_rp) AS cogs
			FROM sale_return_items WHERE sale_item_id=i.id) r ON true
		WHERE i.sale_id=$1`, saleID)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]*original{}
	var id uuid.UUID
	var o original
	_, err = pgx.ForEachRow(rows, []any{&id, &o.productID, &o.unitID, &o.productName, &o.unitName, &o.quantity,
		&o.step, &o.returnedQty, &o.total, &o.cogs, &o.returnedRefund, &o.returnedCogs, &o.inventoryMode}, func() error {
		copied := o
		out[id] = &copied
		return nil
	})
	return out, err
}

type returnLine struct {
	ReturnLine
	source *original
	cogs   num.Money
}

// priceReturn menghitung nilai tiap baris; baris yang sama dihitung kumulatif.
func priceReturn(lines []ReturnLineRequest, sold map[uuid.UUID]*original) (out []returnLine, total num.Money, err error) {
	for i, l := range lines {
		field := fmt.Sprintf("items[%d]", i)
		o, ok := sold[l.SaleItemID]
		if !ok {
			return nil, 0, httpx.Invalid(field+".sale_item_id", "bukan baris nota ini")
		}
		if o.inventoryMode == inventory.Recipe {
			return nil, 0, httpx.Unprocessable("RECIPE_RETURN_NOT_ALLOWED", "Produk racikan tidak dapat diretur.")
		}
		if l.Condition != sellable && l.Condition != damaged {
			return nil, 0, httpx.Invalid(field+".condition", "SELLABLE atau DAMAGED")
		}
		if err := inventory.CheckStep(field+".quantity", l.Quantity, o.step); err != nil {
			return nil, 0, err
		}
		after := o.returnedQty.Add(l.Quantity.Decimal)
		if after.GreaterThan(o.quantity.Decimal) {
			return nil, 0, httpx.Invalid(field+".quantity", "melebihi sisa yang bisa diretur")
		}
		refund := num.Portion(o.total, o.returnedQty.Decimal, l.Quantity.Decimal, o.quantity.Decimal, o.returnedRefund)
		cost := num.Portion(o.cogs, o.returnedQty.Decimal, l.Quantity.Decimal, o.quantity.Decimal, o.returnedCogs)
		o.returnedQty = num.Qty{Decimal: after}
		o.returnedRefund += refund
		o.returnedCogs += cost
		total += refund
		out = append(out, returnLine{ReturnLine{l.SaleItemID, o.productName, o.unitName, l.Quantity, l.Condition, refund}, o, cost})
	}
	if total <= 0 {
		return nil, 0, httpx.Invalid("items", "nilai retur Rp0 tidak bisa diproses")
	}
	return out, total, nil
}

func checkReturnShape(lines []ReturnLineRequest) error {
	if len(lines) < 1 || len(lines) > 100 {
		return httpx.Invalid("items", "jumlah baris 1 sampai 100")
	}
	for i, l := range lines {
		if !l.Quantity.GreaterThan(decimal.Zero) {
			return httpx.Invalid(fmt.Sprintf("items[%d].quantity", i), "harus lebih dari 0")
		}
	}
	return nil
}

// @Summary  Hitung uang kembali sebelum retur diposting
// @Tags     sales
// @Accept   json
// @Produce  json
// @Param    id   path     string               true "ID nota"
// @Param    body body     ReturnPreviewRequest true "Baris"
// @Success  200  {object} object{data=ReturnPreview}
// @Failure  422  {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/sales/{id}/returns/preview [post]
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
	if err := checkReturnShape(in.Items); err != nil {
		httpx.Fail(c, err)
		return
	}
	if _, err := visible(ctx, h.d.Pool, auth.From(c), id); err != nil {
		httpx.Fail(c, err)
		return
	}
	sold, err := originals(ctx, h.d.Pool, id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	lines, total, err := priceReturn(in.Items, sold)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	out := ReturnPreview{TotalRp: total}
	for _, l := range lines {
		out.Items = append(out.Items, l.ReturnLine)
	}
	httpx.Data(c, http.StatusOK, out)
}

// @Summary     Retur sebagian atau seluruh nota
// @Description Nota asli tidak diubah. Tunai diambil dari shift terbuka yang dipilih.
// @Tags        sales
// @Accept      json
// @Produce     json
// @Param       id              path     string            true "ID nota"
// @Param       Idempotency-Key header   string            true "Key"
// @Param       body            body     SaleReturnRequest true "Retur"
// @Success     201             {object} object{data=SaleReturn}
// @Failure     409             {object} httpx.ErrorEnvelope
// @Failure     422             {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/sales/{id}/returns [post]
func (h *handler) postReturn(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in SaleReturnRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	actor := auth.From(c)
	request, err := idempotency.FromHTTP(c, actor.UserID, "sale.return", in)
	if err == nil {
		err = checkReturnShape(in.Items)
	}
	var reason string
	if err == nil {
		reason, err = httpx.Text("reason", in.Reason, 500)
	}
	if err == nil && in.ExpectedTotalRp == nil {
		err = httpx.Invalid("expected_total_rp", "wajib diisi")
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	status, body, err := idempotency.Run(ctx, h.d.Pool, request, func(tx pgx.Tx) (idempotency.Result, error) {
		if _, err := visible(ctx, tx, actor, id); err != nil {
			return idempotency.Result{}, err
		}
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

// applyReturn: lock shift, lalu produk dan stok, baru membaca jumlah yang sudah
// diretur. Lock produk inilah yang mencegah dua retur melampaui batas.
func (h *handler) applyReturn(ctx context.Context, tx pgx.Tx, actor auth.Actor, saleID uuid.UUID, reason string, in SaleReturnRequest) (SaleReturn, error) {
	var none SaleReturn
	if in.CashierSessionID != nil {
		if _, err := cashier.LockAnyOpenSession(ctx, tx, *in.CashierSessionID); err != nil {
			return none, err
		}
	}
	var productIDs []uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT array_agg(DISTINCT product_id) FROM sale_items WHERE sale_id=$1`, saleID).Scan(&productIDs); err != nil {
		return none, err
	}
	states, err := inventory.Lock(ctx, tx, productIDs)
	if err != nil {
		return none, err
	}
	sold, err := originals(ctx, tx, saleID)
	if err != nil {
		return none, err
	}
	lines, total, err := priceReturn(in.Items, sold)
	if err != nil {
		return none, err
	}
	if total != *in.ExpectedTotalRp {
		return none, httpx.Conflict("RETURN_CHANGED", "Nilai retur berubah. Muat ulang lalu hitung lagi.")
	}
	paid, err := payments.ValidateRefund(total, in.Payments)
	if err != nil {
		return none, err
	}
	var cashAmount num.Money
	for _, p := range paid {
		if p.Method == "CASH" {
			cashAmount = p.Amount
		}
	}
	switch {
	case cashAmount > 0 && in.CashierSessionID == nil:
		return none, httpx.Invalid("cashier_session_id", "wajib untuk pengembalian tunai")
	case cashAmount == 0 && in.CashierSessionID != nil:
		return none, httpx.Invalid("cashier_session_id", "hanya untuk pengembalian tunai")
	case cashAmount > 0:
		if err := cashier.RequireCash(ctx, tx, *in.CashierSessionID, cashAmount); err != nil {
			return none, err
		}
	}

	var sequence int64
	if err := tx.QueryRow(ctx, `SELECT next_number('sale_return')`).Scan(&sequence); err != nil {
		return none, err
	}
	out := SaleReturn{ID: uuid.New(), Number: fmt.Sprintf("SR-%06d", sequence), SaleID: saleID, PostedAt: h.d.Clock.Now(),
		ActorName: actor.DisplayName, Reason: reason, TotalRp: total, Payments: []ReturnPayment{}}

	var moves []inventory.Movement
	var cogs, loss num.Money
	itemIDs := make([]uuid.UUID, len(lines))
	for i, l := range lines {
		itemIDs[i] = uuid.New()
		cogs += l.cogs
		out.Items = append(out.Items, l.ReturnLine)
		if l.Condition == damaged {
			loss += l.cogs
			continue
		}
		move, err := states[l.source.productID].Receive("SALE_RETURN", itemIDs[i], l.source.unitID, l.Quantity, l.cogs)
		if err != nil {
			return none, err
		}
		moves = append(moves, move)
	}

	if _, err := tx.Exec(ctx, `INSERT INTO sale_returns(id,number,sale_id,cashier_session_id,actor_id,actor_name_snapshot,reason,
		total_rp,cogs_rp,loss_rp,posted_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		out.ID, out.Number, saleID, in.CashierSessionID, actor.UserID, actor.DisplayName, reason, total, cogs, loss, out.PostedAt); err != nil {
		return none, err
	}
	for i, l := range lines {
		if _, err := tx.Exec(ctx, `INSERT INTO sale_return_items(id,return_id,line_no,sale_item_id,quantity,condition,refund_rp,cogs_rp)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, itemIDs[i], out.ID, i+1, l.SaleItemID, l.Quantity, l.Condition, l.RefundRp, l.cogs); err != nil {
			return none, err
		}
	}
	for _, p := range paid {
		paymentID := uuid.New()
		if _, err := tx.Exec(ctx, `INSERT INTO sale_return_payments(id,return_id,method,amount_rp,external_reference,recorded_at)
			VALUES($1,$2,$3,$4,NULLIF($5,''),$6)`, paymentID, out.ID, p.Method, p.Amount, p.ExternalReference, out.PostedAt); err != nil {
			return none, err
		}
		view := ReturnPayment{Method: p.Method, AmountRp: p.Amount}
		if p.ExternalReference != "" {
			reference := p.ExternalReference
			view.ExternalReference = &reference
		}
		out.Payments = append(out.Payments, view)
		if p.Method != "CASH" {
			continue
		}
		if err := cashier.Record(ctx, tx, cashier.Movement{SessionID: *in.CashierSessionID, SourceID: paymentID, ActorID: actor.UserID,
			Direction: "OUT", SourceType: "SALE_RETURN", Amount: p.Amount}); err != nil {
			return none, err
		}
	}
	if len(moves) > 0 {
		if _, err := inventory.Save(ctx, tx, "SALE_RETURN", out.ID, states, moves); err != nil {
			return none, err
		}
	}
	return out, audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "sale.return", EntityType: "sale", EntityID: &saleID,
		After: map[string]any{"number": out.Number, "total_rp": total, "loss_rp": loss}, Reason: reason})
}

// saleReturns membaca semua retur satu nota, urut waktu.
func saleReturns(ctx context.Context, q db.Querier, saleID uuid.UUID) ([]SaleReturn, error) {
	rows, err := q.Query(ctx, `SELECT id,number,sale_id,posted_at,actor_name_snapshot,reason,total_rp
		FROM sale_returns WHERE sale_id=$1 ORDER BY posted_at,number`, saleID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (s SaleReturn, err error) {
		err = r.Scan(&s.ID, &s.Number, &s.SaleID, &s.PostedAt, &s.ActorName, &s.Reason, &s.TotalRp)
		return s, err
	})
	if err != nil {
		return nil, err
	}
	for i := range out {
		rows, err := q.Query(ctx, `SELECT r.sale_item_id,s.product_name_snapshot,s.unit_name_snapshot,r.quantity,r.condition,r.refund_rp
			FROM sale_return_items r JOIN sale_items s ON s.id=r.sale_item_id WHERE r.return_id=$1 ORDER BY r.line_no`, out[i].ID)
		if err != nil {
			return nil, err
		}
		if out[i].Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ReturnLine]); err != nil {
			return nil, err
		}
		rows, err = q.Query(ctx, `SELECT method,amount_rp,external_reference FROM sale_return_payments WHERE return_id=$1 ORDER BY method,id`, out[i].ID)
		if err != nil {
			return nil, err
		}
		if out[i].Payments, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ReturnPayment]); err != nil {
			return nil, err
		}
	}
	if out == nil {
		out = []SaleReturn{}
	}
	return out, nil
}
