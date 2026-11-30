package sales

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

// SaleSummary: CogsRp hanya diisi untuk pemegang reports.cost.
type SaleSummary struct {
	ID               uuid.UUID  `json:"id"`
	Number           string     `json:"number"`
	Status           string     `json:"status"`
	CashierSessionID uuid.UUID  `json:"cashier_session_id"`
	CashierID        uuid.UUID  `json:"cashier_id"`
	CashierName      string     `json:"cashier_name"`
	TotalRp          num.Money  `json:"total_rp"`
	PostedAt         time.Time  `json:"posted_at"`
	CogsRp           *num.Money `json:"cogs_rp,omitempty"`
}

type SaleItem struct {
	ID            uuid.UUID  `json:"id"`
	ReturnedQty   num.Qty    `json:"returned_qty"`
	ProductID     uuid.UUID  `json:"product_id"`
	ProductUnitID uuid.UUID  `json:"product_unit_id"`
	SKU           string     `json:"sku"`
	ProductName   string     `json:"product_name"`
	UnitName      string     `json:"unit_name"`
	Quantity      num.Qty    `json:"quantity"`
	UnitPriceRp   num.Money  `json:"unit_price_rp"`
	LineTotalRp   num.Money  `json:"line_total_rp"`
	CogsRp        *num.Money `json:"cogs_rp,omitempty"`
}

type SaleDetail struct {
	SaleSummary
	Items    []SaleItem    `json:"items"`
	Payments []SalePayment `json:"payments"`
	Returns  []SaleReturn  `json:"returns"`
}

type ReceiptItem struct {
	SKU         string    `json:"sku"`
	ProductName string    `json:"product_name"`
	UnitName    string    `json:"unit_name"`
	Quantity    num.Qty   `json:"quantity"`
	UnitPriceRp num.Money `json:"unit_price_rp"`
	LineTotalRp num.Money `json:"line_total_rp"`
}

type Receipt struct {
	Number               string        `json:"number"`
	PostedAt             time.Time     `json:"posted_at"`
	StoreNameSnapshot    string        `json:"store_name_snapshot"`
	StoreAddressSnapshot string        `json:"store_address_snapshot"`
	CashierNameSnapshot  string        `json:"cashier_name_snapshot"`
	Items                []ReceiptItem `json:"items"`
	TotalRp              num.Money     `json:"total_rp"`
	Payments             []SalePayment `json:"payments"`
	Currency             string        `json:"currency"`
}

const summaryQuery = `SELECT t.id,t.number,t.status,t.cashier_session_id,t.cashier_id,t.cashier_name_snapshot,t.total_rp,t.posted_at,t.cogs_rp
	FROM sales t`

func scanSummary(withCost bool) func(pgx.Row) (SaleSummary, error) {
	return func(row pgx.Row) (s SaleSummary, err error) {
		var cogs num.Money
		err = row.Scan(&s.ID, &s.Number, &s.Status, &s.CashierSessionID, &s.CashierID, &s.CashierName, &s.TotalRp, &s.PostedAt, &cogs)
		if withCost {
			s.CogsRp = &cogs
		}
		return s, err
	}
}

// visible membaca satu penjualan; milik kasir lain dianggap tidak ada.
func visible(ctx context.Context, q db.Querier, actor auth.Actor, id uuid.UUID) (SaleSummary, error) {
	s, err := scanSummary(actor.Has("reports.cost"))(q.QueryRow(ctx, summaryQuery+` WHERE t.id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && s.CashierID != actor.UserID && !actor.Has("sales.read.all")) {
		return s, httpx.NotFound()
	}
	return s, err
}

func items(ctx context.Context, q db.Querier, saleID uuid.UUID, withCost bool) ([]SaleItem, error) {
	rows, err := q.Query(ctx, `SELECT id,(SELECT coalesce(sum(quantity),0) FROM sale_return_items r WHERE r.sale_item_id=i.id),
		product_id,product_unit_id,sku_snapshot,product_name_snapshot,unit_name_snapshot,quantity,
		unit_price_rp,line_total_rp,cogs_rp FROM sale_items i WHERE sale_id=$1 ORDER BY line_no`, saleID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (it SaleItem, err error) {
		var cogs num.Money
		err = r.Scan(&it.ID, &it.ReturnedQty, &it.ProductID, &it.ProductUnitID, &it.SKU, &it.ProductName, &it.UnitName, &it.Quantity, &it.UnitPriceRp, &it.LineTotalRp, &cogs)
		if withCost {
			it.CogsRp = &cogs
		}
		return it, err
	})
}

func salePayments(ctx context.Context, q db.Querier, saleID uuid.UUID) ([]SalePayment, error) {
	rows, err := q.Query(ctx, `SELECT method,amount_rp,tendered_rp,change_rp,external_reference,verification
		FROM sale_payments WHERE sale_id=$1 ORDER BY method,id`, saleID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[SalePayment])
}

// @Summary     Riwayat penjualan, terbaru dulu
// @Description Tanpa sales.read.all hanya penjualan milik sendiri.
// @Tags        sales
// @Produce     json
// @Param       cashier_session_id query    string false "Shift"
// @Param       search             query    string false "Sebagian nomor struk, maks 50"
// @Param       from               query    string false "YYYY-MM-DD, zona toko"
// @Param       to                 query    string false "YYYY-MM-DD, inklusif"
// @Param       cursor            query    string false "Cursor"
// @Param       limit              query    int    false "1-100"
// @Success     200                {object} object{data=[]SaleSummary,meta=httpx.Meta}
// @Router      /api/v1/sales [get]
func (h *handler) listSales(c *gin.Context) {
	actor := auth.From(c)
	filter := &db.Filter{}
	if !actor.Has("sales.read.all") {
		filter.Add("t.cashier_id = ?", actor.UserID)
	}
	if raw := c.Query("cashier_session_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			httpx.Fail(c, httpx.Invalid("cashier_session_id", "bukan UUID"))
			return
		}
		filter.Add("t.cashier_session_id = ?", id)
	}
	if err := filter.History(c, actor.Timezone, "t.number"); err != nil {
		httpx.Fail(c, err)
		return
	}
	db.ListNewest(c, h.d.Pool, summaryQuery, filter, scanSummary(actor.Has("reports.cost")),
		func(s SaleSummary) (time.Time, uuid.UUID) { return s.PostedAt, s.ID })
}

// @Summary  Detail penjualan
// @Tags     sales
// @Produce  json
// @Param    id  path     string true "ID"
// @Success  200 {object} object{data=SaleDetail}
// @Failure  404 {object} httpx.ErrorEnvelope
// @Router   /api/v1/sales/{id} [get]
func (h *handler) getSale(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := auth.From(c)
	var out SaleDetail
	out.SaleSummary, err = visible(ctx, h.d.Pool, actor, id)
	if err == nil {
		out.Items, err = items(ctx, h.d.Pool, id, actor.Has("reports.cost"))
	}
	if err == nil {
		out.Payments, err = salePayments(ctx, h.d.Pool, id)
	}
	if err == nil {
		out.Returns, err = saleReturns(ctx, h.d.Pool, id)
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusOK, out)
}

// @Summary     Data struk
// @Description Memakai snapshot saat transaksi; membaca ulang tidak mengubah apa pun.
// @Tags        sales
// @Produce     json
// @Param       id  path     string true "ID"
// @Success     200 {object} object{data=Receipt}
// @Failure     404 {object} httpx.ErrorEnvelope
// @Router      /api/v1/sales/{id}/receipt [get]
func (h *handler) receipt(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	summary, err := visible(ctx, h.d.Pool, auth.From(c), id)
	out := Receipt{Number: summary.Number, PostedAt: summary.PostedAt, TotalRp: summary.TotalRp}
	if err == nil {
		err = h.d.Pool.QueryRow(ctx, `SELECT store_name_snapshot,store_address_snapshot,cashier_name_snapshot,currency FROM sales WHERE id=$1`, id).
			Scan(&out.StoreNameSnapshot, &out.StoreAddressSnapshot, &out.CashierNameSnapshot, &out.Currency)
	}
	if err == nil {
		var lines []SaleItem
		lines, err = items(ctx, h.d.Pool, id, false)
		for _, l := range lines {
			out.Items = append(out.Items, ReceiptItem{l.SKU, l.ProductName, l.UnitName, l.Quantity, l.UnitPriceRp, l.LineTotalRp})
		}
	}
	if err == nil {
		out.Payments, err = salePayments(ctx, h.d.Pool, id)
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusOK, out)
}
