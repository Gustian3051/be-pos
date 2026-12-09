package purchasing

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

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

const maxLines = 100

type ItemRequest struct {
	ProductUnitID            uuid.UUID  `json:"product_unit_id"`
	Quantity                 num.Qty    `json:"quantity"`
	AcquisitionCostRp        *num.Money `json:"acquisition_cost_rp"`
	ExpectedInventoryVersion int64      `json:"expected_inventory_version,string"`
}

type PurchaseRequest struct {
	SupplierID       uuid.UUID        `json:"supplier_id"`
	SupplierInvoice  string           `json:"supplier_invoice"`
	Items            []ItemRequest    `json:"items"`
	Payments         []payments.Input `json:"payments"`
	CashierSessionID *uuid.UUID       `json:"cashier_session_id"`
}

type Item struct {
	ID                uuid.UUID `json:"id"`
	LineNo            int       `json:"line_no"`
	ProductID         uuid.UUID `json:"product_id"`
	ProductUnitID     uuid.UUID `json:"product_unit_id"`
	SKU               string    `json:"sku"`
	ProductName       string    `json:"product_name"`
	UnitName          string    `json:"unit_name"`
	Quantity          num.Qty   `json:"quantity"`
	Factor            num.Qty   `json:"factor"`
	BaseQty           num.Qty   `json:"base_qty"`
	AcquisitionCostRp num.Money `json:"acquisition_cost_rp"`
	ReturnedQty       num.Qty   `json:"returned_qty"`
	EffectiveCostRp   num.Money `json:"effective_cost_rp"` // setelah koreksi harga
}

type PaymentView struct {
	Method            string    `json:"method"`
	AmountRp          num.Money `json:"amount_rp"`
	CashSource        *string   `json:"cash_source"`
	ExternalReference *string   `json:"external_reference"`
}

type Summary struct {
	ID               uuid.UUID  `json:"id"`
	Number           string     `json:"number"`
	Status           string     `json:"status"`
	SupplierID       uuid.UUID  `json:"supplier_id"`
	SupplierName     string     `json:"supplier_name"`
	SupplierInvoice  *string    `json:"supplier_invoice"`
	CashierSessionID *uuid.UUID `json:"cashier_session_id"`
	TotalRp          num.Money  `json:"total_rp"`
	PostedAt         time.Time  `json:"posted_at"`
}

type Purchase struct {
	Summary
	Items       []Item        `json:"items"`
	Payments    []PaymentView `json:"payments"`
	Returns     []Return      `json:"returns"`
	Corrections []Correction  `json:"corrections"`
	// Hanya pada respons posting.
	Affected []inventory.OperationVersion `json:"affected_inventory_versions,omitempty"`
}

const summaryQuery = `SELECT t.id,t.number,t.status,t.supplier_id,t.supplier_name_snapshot,t.supplier_invoice,
	t.cashier_session_id,t.total_rp,t.posted_at FROM purchases t`

func scanSummary(row pgx.Row) (s Summary, err error) {
	err = row.Scan(&s.ID, &s.Number, &s.Status, &s.SupplierID, &s.SupplierName, &s.SupplierInvoice,
		&s.CashierSessionID, &s.TotalRp, &s.PostedAt)
	return s, err
}

func load(ctx context.Context, q db.Querier, id uuid.UUID) (Purchase, error) {
	var p Purchase
	var err error
	p.Summary, err = scanSummary(q.QueryRow(ctx, summaryQuery+` WHERE t.id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return p, httpx.NotFound()
	}
	if err != nil {
		return p, err
	}
	rows, err := q.Query(ctx, `SELECT id,line_no,product_id,product_unit_id,sku_snapshot,product_name_snapshot,unit_name_snapshot,
		quantity,factor_snapshot,base_qty,acquisition_cost_rp,
		(SELECT coalesce(sum(r.quantity),0) FROM purchase_return_items r WHERE r.purchase_item_id=i.id),
		coalesce((SELECT c.new_cost_rp FROM purchase_correction_items c WHERE c.purchase_item_id=i.id ORDER BY c.revision DESC LIMIT 1),i.acquisition_cost_rp)
		FROM purchase_items i WHERE purchase_id=$1 ORDER BY line_no`, id)
	if err != nil {
		return p, err
	}
	if p.Items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Item]); err != nil {
		return p, err
	}
	rows, err = q.Query(ctx, `SELECT method,amount_rp,cash_source,external_reference FROM purchase_payments
		WHERE purchase_id=$1 ORDER BY method,cash_source`, id)
	if err != nil {
		return p, err
	}
	p.Payments, err = pgx.CollectRows(rows, pgx.RowToStructByPos[PaymentView])
	return p, err
}

// checkRequest memvalidasi bentuk dan pembayaran sebelum menyentuh database.
func checkRequest(in *PurchaseRequest, actor auth.Actor) (num.Money, []payments.Payment, error) {
	invoice, err := httpx.OptionalText("supplier_invoice", in.SupplierInvoice, 100)
	if err != nil {
		return 0, nil, err
	}
	in.SupplierInvoice = invoice
	if len(in.Items) < 1 || len(in.Items) > maxLines {
		return 0, nil, httpx.Invalid("items", "jumlah baris 1 sampai 100")
	}
	var total num.Money
	for _, it := range in.Items {
		if it.AcquisitionCostRp == nil {
			return 0, nil, httpx.Invalid("acquisition_cost_rp", "wajib diisi")
		}
		if total, err = num.AddMoney(total, *it.AcquisitionCostRp); err != nil {
			return 0, nil, httpx.Invalid("acquisition_cost_rp", "total di luar batas")
		}
	}
	if total <= 0 {
		return 0, nil, httpx.Invalid("items", "total pembelian harus lebih dari 0")
	}
	paid, err := payments.ValidatePurchase(total, in.Payments)
	if err != nil {
		return 0, nil, err
	}
	fromDrawer := false
	for _, p := range paid {
		fromDrawer = fromDrawer || p.CashSource == "REGISTER"
	}
	switch {
	case fromDrawer && !actor.Has("cashier.open"):
		return 0, nil, httpx.Forbidden()
	case fromDrawer && in.CashierSessionID == nil:
		return 0, nil, httpx.Invalid("cashier_session_id", "wajib untuk kas laci")
	case !fromDrawer && in.CashierSessionID != nil:
		return 0, nil, httpx.Invalid("cashier_session_id", "hanya untuk kas laci")
	}
	return total, paid, nil
}

// post: lock shift, lalu produk dan stok, lalu menulis semuanya sekaligus.
func (h *handler) post(ctx context.Context, tx pgx.Tx, actor auth.Actor, in PurchaseRequest, total num.Money,
	paid []payments.Payment) (Purchase, error) {
	var out Purchase
	if in.CashierSessionID != nil {
		if _, err := cashier.LockOpenSession(ctx, tx, *in.CashierSessionID, actor.UserID); err != nil {
			return out, err
		}
		expected, err := cashier.ExpectedCash(ctx, tx, *in.CashierSessionID)
		if err != nil {
			return out, err
		}
		for _, p := range paid {
			if p.CashSource == "REGISTER" && p.Amount > expected {
				return out, httpx.Conflict("INSUFFICIENT_DRAWER_CASH", "Kas laci tidak mencukupi.")
			}
		}
	}
	var supplierName string
	err := tx.QueryRow(ctx, `SELECT name FROM suppliers WHERE id=$1 AND is_active FOR SHARE`, in.SupplierID).Scan(&supplierName)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, httpx.Invalid("supplier_id", "supplier tidak ada atau nonaktif")
	}
	if err != nil {
		return out, err
	}

	ids := make([]uuid.UUID, len(in.Items))
	for i, it := range in.Items {
		ids[i] = it.ProductUnitID
	}
	units, err := inventory.ResolveUnits(ctx, tx, ids)
	if err != nil {
		return out, err
	}
	productIDs := make([]uuid.UUID, len(ids))
	for i, id := range ids {
		productIDs[i] = units[id].ProductID
	}
	states, err := inventory.Lock(ctx, tx, productIDs)
	if err != nil {
		return out, err
	}
	// Konfigurasi dibaca ulang setelah produk terkunci.
	if units, err = inventory.ResolveUnits(ctx, tx, ids); err != nil {
		return out, err
	}
	for i, item := range in.Items {
		if units[item.ProductUnitID].InventoryMode == inventory.Recipe {
			return out, httpx.Invalid(fmt.Sprintf("items[%d].product_unit_id", i),
				"produk racikan tidak bisa dibeli langsung")
		}
	}

	purchaseID, now := uuid.New(), h.d.Clock.Now()
	var sequence int64
	if err := tx.QueryRow(ctx, `SELECT next_number('purchase')`).Scan(&sequence); err != nil {
		return out, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO purchases(id,number,supplier_id,supplier_name_snapshot,actor_id,cashier_session_id,
		supplier_invoice,status,total_rp,posted_at) VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),'POSTED',$8,$9)`,
		purchaseID, fmt.Sprintf("PU-%06d", sequence), in.SupplierID, supplierName, actor.UserID, in.CashierSessionID,
		in.SupplierInvoice, total, now); err != nil {
		return out, err
	}

	var moves []inventory.Movement
	for i, it := range in.Items {
		u := units[it.ProductUnitID]
		s := states[u.ProductID]
		if s.Version != it.ExpectedInventoryVersion {
			return out, inventory.Changed(u.ProductID)
		}
		if !u.Purchasable || !u.Active || !u.ProductActive {
			return out, httpx.Unprocessable("UNIT_NOT_PURCHASABLE", "Unit tidak dapat dibeli.",
				httpx.Detail{Field: fmt.Sprintf("items[%d].product_unit_id", i), Reason: "tidak dapat dibeli"})
		}
		if err := inventory.CheckStep(fmt.Sprintf("items[%d].quantity", i), it.Quantity, u.Step); err != nil {
			return out, err
		}
		itemID := uuid.New()
		move, err := s.Receive("PURCHASE", itemID, it.ProductUnitID, it.Quantity, *it.AcquisitionCostRp)
		if err != nil {
			return out, err
		}
		moves = append(moves, move)
		if _, err := tx.Exec(ctx, `INSERT INTO purchase_items(id,purchase_id,line_no,product_id,product_unit_id,sku_snapshot,
			product_name_snapshot,unit_name_snapshot,quantity,factor_snapshot,base_qty,acquisition_cost_rp)
			SELECT $1,$2,$3,p.id,pu.id,p.sku,p.name,m.name,$5,pu.factor,$6,$7
			FROM product_units pu JOIN products p ON p.id=pu.product_id JOIN units m ON m.id=pu.unit_id WHERE pu.id=$4`,
			itemID, purchaseID, i+1, it.ProductUnitID, it.Quantity, move.BaseDelta.String(), *it.AcquisitionCostRp); err != nil {
			return out, err
		}
	}

	for _, p := range paid {
		paymentID := uuid.New()
		if _, err := tx.Exec(ctx, `INSERT INTO purchase_payments(id,purchase_id,method,amount_rp,cash_source,external_reference,recorded_at)
			VALUES($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,''),$7)`,
			paymentID, purchaseID, p.Method, p.Amount, p.CashSource, p.ExternalReference, now); err != nil {
			return out, err
		}
		if p.CashSource != "REGISTER" {
			continue
		}
		if err := cashier.Record(ctx, tx, cashier.Movement{SessionID: *in.CashierSessionID, SourceID: paymentID, ActorID: actor.UserID,
			Direction: "OUT", SourceType: "PURCHASE_PAYMENT", Amount: p.Amount}); err != nil {
			return out, err
		}
	}

	versions, err := inventory.Save(ctx, tx, "PURCHASE", purchaseID, states, moves)
	if err != nil {
		return out, err
	}
	if out, err = load(ctx, tx, purchaseID); err != nil {
		return out, err
	}
	if err := audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "purchase.post", EntityType: "purchase",
		EntityID: &purchaseID, After: out.Summary}); err != nil {
		return out, err
	}
	out.Affected = inventory.AffectedVersions(versions)
	return out, nil
}

// @Summary     Posting pembelian lunas yang sudah diterima
// @Description Kas laci (cash_source REGISTER) butuh shift terbuka milik sendiri.
// @Tags        purchasing
// @Accept      json
// @Produce     json
// @Param       Idempotency-Key header   string          true "Key"
// @Param       body            body     PurchaseRequest true "Pembelian"
// @Success     201             {object} object{data=Purchase}
// @Failure     409             {object} httpx.ErrorEnvelope
// @Failure     422             {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/purchases [post]
func (h *handler) createPurchase(c *gin.Context) {
	var in PurchaseRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	actor := auth.From(c)
	request, err := idempotency.FromHTTP(c, actor.UserID, "purchase.post", in)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	total, paid, err := checkRequest(&in, actor)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	status, body, err := idempotency.Run(ctx, h.d.Pool, request, func(tx pgx.Tx) (idempotency.Result, error) {
		out, err := h.post(ctx, tx, actor, in, total, paid)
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

// @Summary  Riwayat pembelian, terbaru dulu
// @Tags     purchasing
// @Produce  json
// @Param    supplier_id query    string false "Supplier"
// @Param    search      query    string false "Sebagian nomor atau nomor faktur, maks 50"
// @Param    from        query    string false "YYYY-MM-DD, zona toko"
// @Param    to          query    string false "YYYY-MM-DD, inklusif"
// @Param    cursor     query    string false "Cursor"
// @Param    limit       query    int    false "1-100"
// @Success  200         {object} object{data=[]Summary,meta=httpx.Meta}
// @Router   /api/v1/purchases [get]
func (h *handler) listPurchases(c *gin.Context) {
	filter := &db.Filter{}
	if raw := c.Query("supplier_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			httpx.Fail(c, httpx.Invalid("supplier_id", "bukan UUID"))
			return
		}
		filter.Add("t.supplier_id = ?", id)
	}
	if err := filter.History(c, auth.From(c).Timezone, "t.number", "t.supplier_invoice"); err != nil {
		httpx.Fail(c, err)
		return
	}
	db.ListNewest(c, h.d.Pool, summaryQuery, filter, scanSummary,
		func(s Summary) (time.Time, uuid.UUID) { return s.PostedAt, s.ID })
}

// @Summary  Detail pembelian
// @Tags     purchasing
// @Produce  json
// @Param    id  path     string true "ID"
// @Success  200 {object} object{data=Purchase}
// @Failure  404 {object} httpx.ErrorEnvelope
// @Router   /api/v1/purchases/{id} [get]
func (h *handler) getPurchase(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	out, err := load(ctx, h.d.Pool, id)
	withCost := auth.From(c).Has("reports.cost")
	if err == nil {
		out.Returns, err = loadReturns(ctx, h.d.Pool, id, withCost)
	}
	if err == nil {
		out.Corrections, err = loadCorrections(ctx, h.d.Pool, id, withCost)
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusOK, out)
}

// Checks adalah pemeriksaan rekonsiliasi dokumen pembelian.
var Checks = []inventory.Check{
	{Name: "purchase_totals", Query: `SELECT p.id::text, format('total %s, baris %s, bayar %s', p.total_rp, i.total, pay.total)
		FROM purchases p
		JOIN LATERAL (SELECT coalesce(sum(acquisition_cost_rp),0) AS total FROM purchase_items WHERE purchase_id=p.id) i ON true
		JOIN LATERAL (SELECT coalesce(sum(amount_rp),0) AS total FROM purchase_payments WHERE purchase_id=p.id) pay ON true
		WHERE p.total_rp <> i.total OR p.total_rp <> pay.total`},
	{Name: "purchase_stock", Query: `SELECT i.id::text, 'baris pembelian tidak cocok dengan ledger'
		FROM purchase_items i LEFT JOIN stock_movements m ON m.source_type='PURCHASE' AND m.source_item_id=i.id
		WHERE m.id IS NULL OR m.base_delta <> i.base_qty OR m.value_delta_rp <> i.acquisition_cost_rp`},
	{Name: "purchase_cash", Query: `SELECT pay.id::text, 'pembayaran laci tidak cocok dengan mutasi kas'
		FROM purchase_payments pay LEFT JOIN cash_movements m ON m.source_type='PURCHASE_PAYMENT' AND m.source_id=pay.id
		WHERE (pay.cash_source='REGISTER' AND (m.id IS NULL OR m.amount_rp <> pay.amount_rp OR m.direction <> 'OUT'))
		   OR (pay.cash_source IS DISTINCT FROM 'REGISTER' AND m.id IS NOT NULL)`},
	{Name: "purchase_return_limit", Query: `SELECT i.id::text, format('beli %s, retur %s', i.quantity, sum(r.quantity))
		FROM purchase_items i JOIN purchase_return_items r ON r.purchase_item_id=i.id GROUP BY i.id HAVING sum(r.quantity) > i.quantity`},
	{Name: "purchase_return_totals", Query: `SELECT t.id::text, format('kembali %s, baris %s, bayar %s', t.refund_rp, i.total, p.total)
		FROM purchase_returns t
		JOIN LATERAL (SELECT coalesce(sum(refund_rp),0) AS total, coalesce(sum(stock_value_rp),0) AS stock FROM purchase_return_items WHERE return_id=t.id) i ON true
		JOIN LATERAL (SELECT coalesce(sum(amount_rp),0) AS total FROM purchase_return_payments WHERE return_id=t.id) p ON true
		WHERE t.refund_rp <> i.total OR t.refund_rp <> p.total OR t.stock_value_rp <> i.stock`},
	{Name: "purchase_return_stock", Query: `SELECT i.id::text, 'baris retur supplier tidak cocok dengan ledger'
		FROM purchase_return_items i LEFT JOIN stock_movements m ON m.source_type='PURCHASE_RETURN' AND m.source_item_id=i.id
		WHERE m.id IS NULL OR m.value_delta_rp <> -i.stock_value_rp`},
	{Name: "purchase_return_cash", Query: `SELECT p.id::text, 'uang retur supplier tidak cocok dengan mutasi kas'
		FROM purchase_return_payments p LEFT JOIN cash_movements m ON m.source_type='PURCHASE_RETURN' AND m.source_id=p.id
		WHERE (p.cash_source='REGISTER' AND (m.id IS NULL OR m.amount_rp <> p.amount_rp OR m.direction <> 'IN'))
		   OR (p.cash_source IS DISTINCT FROM 'REGISTER' AND m.id IS NOT NULL)`},
	{Name: "purchase_correction_totals", Query: `SELECT c.id::text, format('selisih %s/%s, baris %s/%s', c.delta_rp, c.inventory_delta_rp, i.delta, i.stock)
		FROM purchase_corrections c
		JOIN LATERAL (SELECT coalesce(sum(new_cost_rp-old_cost_rp),0) AS delta, coalesce(sum(inventory_delta_rp),0) AS stock
			FROM purchase_correction_items WHERE correction_id=c.id) i ON true
		WHERE c.delta_rp <> i.delta OR c.inventory_delta_rp <> i.stock`},
	{Name: "purchase_correction_stock", Query: `SELECT i.id::text, 'koreksi harga tidak cocok dengan ledger'
		FROM purchase_correction_items i LEFT JOIN stock_movements m ON m.source_type='PURCHASE_CORRECTION' AND m.source_item_id=i.id
		WHERE coalesce(m.value_delta_rp,0) <> i.inventory_delta_rp`},
	{Name: "purchase_correction_cash", Query: `SELECT c.id::text, 'selisih laci tidak cocok dengan mutasi kas'
		FROM purchase_corrections c LEFT JOIN cash_movements m ON m.source_type='PURCHASE_CORRECTION' AND m.source_id=c.id
		WHERE (c.settlement='REGISTER' AND c.delta_rp <> 0 AND (m.id IS NULL
				OR m.amount_rp <> abs(c.delta_rp) OR m.direction <> CASE WHEN c.delta_rp > 0 THEN 'OUT' ELSE 'IN' END))
		   OR ((c.settlement='EXTERNAL' OR c.delta_rp = 0) AND m.id IS NOT NULL)`},
}
