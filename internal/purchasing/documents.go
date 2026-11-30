package purchasing

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/num"
)

// Nilai yang berasal dari HPP rata-rata (stock_value, inventory_delta,
// variance) hanya diisi untuk pemegang reports.cost.

type ReturnLine struct {
	PurchaseItemID uuid.UUID  `json:"purchase_item_id"`
	ProductName    string     `json:"product_name"`
	UnitName       string     `json:"unit_name"`
	Quantity       num.Qty    `json:"quantity"`
	RefundRp       num.Money  `json:"refund_rp"`
	StockValueRp   *num.Money `json:"stock_value_rp,omitempty"`
}

type ReturnPayment struct {
	Method            string    `json:"method"`
	AmountRp          num.Money `json:"amount_rp"`
	CashSource        *string   `json:"cash_source"`
	ExternalReference *string   `json:"external_reference"`
}

type Return struct {
	ID           uuid.UUID       `json:"id"`
	Number       string          `json:"number"`
	PurchaseID   uuid.UUID       `json:"purchase_id"`
	PostedAt     time.Time       `json:"posted_at"`
	ActorName    string          `json:"actor_name"`
	Reason       string          `json:"reason"`
	RefundRp     num.Money       `json:"refund_rp"`
	StockValueRp *num.Money      `json:"stock_value_rp,omitempty"`
	Items        []ReturnLine    `json:"items"`
	Payments     []ReturnPayment `json:"payments"`
}

type CorrectionLine struct {
	PurchaseItemID uuid.UUID `json:"purchase_item_id"`
	ProductName    string    `json:"product_name"`
	UnitName       string    `json:"unit_name"`
	OldCostRp      num.Money `json:"old_cost_rp"`
	NewCostRp      num.Money `json:"new_cost_rp"`
}

type Correction struct {
	ID               uuid.UUID        `json:"id"`
	Number           string           `json:"number"`
	PurchaseID       uuid.UUID        `json:"purchase_id"`
	PostedAt         time.Time        `json:"posted_at"`
	ActorName        string           `json:"actor_name"`
	Reason           string           `json:"reason"`
	Settlement       string           `json:"settlement"`
	DeltaRp          num.Money        `json:"delta_rp"`
	InventoryDeltaRp *num.Money       `json:"inventory_delta_rp,omitempty"`
	Items            []CorrectionLine `json:"items"`
}

func loadReturns(ctx context.Context, q db.Querier, purchaseID uuid.UUID, withCost bool) ([]Return, error) {
	rows, err := q.Query(ctx, `SELECT id,number,purchase_id,posted_at,actor_name_snapshot,reason,refund_rp,stock_value_rp
		FROM purchase_returns WHERE purchase_id=$1 ORDER BY posted_at,number`, purchaseID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (x Return, err error) {
		var value num.Money
		err = r.Scan(&x.ID, &x.Number, &x.PurchaseID, &x.PostedAt, &x.ActorName, &x.Reason, &x.RefundRp, &value)
		if withCost {
			x.StockValueRp = &value
		}
		return x, err
	})
	if err != nil {
		return nil, err
	}
	for i := range out {
		rows, err := q.Query(ctx, `SELECT r.purchase_item_id,p.product_name_snapshot,p.unit_name_snapshot,r.quantity,r.refund_rp,r.stock_value_rp
			FROM purchase_return_items r JOIN purchase_items p ON p.id=r.purchase_item_id WHERE r.return_id=$1 ORDER BY r.line_no`, out[i].ID)
		if err != nil {
			return nil, err
		}
		if out[i].Items, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (l ReturnLine, err error) {
			var value num.Money
			err = r.Scan(&l.PurchaseItemID, &l.ProductName, &l.UnitName, &l.Quantity, &l.RefundRp, &value)
			if withCost {
				l.StockValueRp = &value
			}
			return l, err
		}); err != nil {
			return nil, err
		}
		rows, err = q.Query(ctx, `SELECT method,amount_rp,cash_source,external_reference FROM purchase_return_payments
			WHERE return_id=$1 ORDER BY method,cash_source,id`, out[i].ID)
		if err != nil {
			return nil, err
		}
		if out[i].Payments, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ReturnPayment]); err != nil {
			return nil, err
		}
	}
	if out == nil {
		out = []Return{}
	}
	return out, nil
}

func loadCorrections(ctx context.Context, q db.Querier, purchaseID uuid.UUID, withCost bool) ([]Correction, error) {
	rows, err := q.Query(ctx, `SELECT id,number,purchase_id,posted_at,actor_name_snapshot,reason,settlement,delta_rp,inventory_delta_rp
		FROM purchase_corrections WHERE purchase_id=$1 ORDER BY posted_at,number`, purchaseID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (x Correction, err error) {
		var inventoryDelta num.Money
		err = r.Scan(&x.ID, &x.Number, &x.PurchaseID, &x.PostedAt, &x.ActorName, &x.Reason, &x.Settlement, &x.DeltaRp, &inventoryDelta)
		if withCost {
			x.InventoryDeltaRp = &inventoryDelta
		}
		return x, err
	})
	if err != nil {
		return nil, err
	}
	for i := range out {
		rows, err := q.Query(ctx, `SELECT c.purchase_item_id,p.product_name_snapshot,p.unit_name_snapshot,c.old_cost_rp,c.new_cost_rp
			FROM purchase_correction_items c JOIN purchase_items p ON p.id=c.purchase_item_id WHERE c.correction_id=$1 ORDER BY c.line_no`, out[i].ID)
		if err != nil {
			return nil, err
		}
		if out[i].Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[CorrectionLine]); err != nil {
			return nil, err
		}
	}
	if out == nil {
		out = []Correction{}
	}
	return out, nil
}

// purchaseLine adalah baris pembelian beserta retur dan koreksi sebelumnya.
type purchaseLine struct {
	productID, unitID     uuid.UUID
	productName, unitName string
	quantity, baseQty     num.Qty
	step, returnedQty     num.Qty
	cost, returnedRefund  num.Money // cost = harga berlaku
	revision              int
}

func purchaseLines(ctx context.Context, q db.Querier, purchaseID uuid.UUID) (map[uuid.UUID]*purchaseLine, error) {
	rows, err := q.Query(ctx, `SELECT i.id,i.product_id,i.product_unit_id,i.product_name_snapshot,i.unit_name_snapshot,i.quantity,i.base_qty,
		pu.quantity_step,coalesce(r.qty,0),coalesce(c.new_cost_rp,i.acquisition_cost_rp),coalesce(r.refund,0)::bigint,coalesce(c.revision,0)
		FROM purchase_items i JOIN product_units pu ON pu.id=i.product_unit_id
		LEFT JOIN LATERAL (SELECT sum(quantity) AS qty, sum(refund_rp) AS refund FROM purchase_return_items WHERE purchase_item_id=i.id) r ON true
		LEFT JOIN LATERAL (SELECT new_cost_rp,revision FROM purchase_correction_items WHERE purchase_item_id=i.id
			ORDER BY revision DESC LIMIT 1) c ON true
		WHERE i.purchase_id=$1`, purchaseID)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]*purchaseLine{}
	var id uuid.UUID
	var l purchaseLine
	_, err = pgx.ForEachRow(rows, []any{&id, &l.productID, &l.unitID, &l.productName, &l.unitName, &l.quantity, &l.baseQty,
		&l.step, &l.returnedQty, &l.cost, &l.returnedRefund, &l.revision}, func() error {
		copied := l
		out[id] = &copied
		return nil
	})
	return out, err
}
