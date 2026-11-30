package inventory

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

type handler struct{ d httpx.Deps }

// Register memasang route stok di bawah rg yang sudah terautentikasi.
func Register(rg *gin.RouterGroup, d httpx.Deps) {
	h := &handler{d}
	read := auth.Require("inventory.read")
	rg.GET("/inventory", read, h.list)
	rg.GET("/inventory/:productId", read, h.detail)
	rg.GET("/inventory/:productId/movements", read, h.movements)
	rg.POST("/inventory/openings", auth.Require("inventory.opening"), h.opening)
	rg.POST("/inventory/adjustments", auth.Require("inventory.adjust"), h.adjustment)
	rg.POST("/inventory/unpacks", auth.Require("inventory.unpack"), h.unpack)
}

type Bucket struct {
	ProductUnitID uuid.UUID `json:"product_unit_id"`
	UnitName      string    `json:"unit_name"`
	Quantity      int64     `json:"quantity,string"`
}

// Balance: ValueRp dan rata-rata hanya diisi untuk pemegang reports.cost.
type Balance struct {
	ProductID          uuid.UUID  `json:"product_id"`
	SKU                string     `json:"sku"`
	Name               string     `json:"name"`
	BaseQty            num.Qty    `json:"base_qty"`
	BaseUnit           string     `json:"base_unit"`
	InventoryMode      string     `json:"inventory_mode"`
	Version            int64      `json:"version,string"`
	LowStock           bool       `json:"low_stock"`
	Buckets            []Bucket   `json:"buckets"`
	ValueRp            *num.Money `json:"value_rp,omitempty"`
	AverageCostPerBase *string    `json:"average_cost_per_base,omitempty"`
}

const balanceQuery = `SELECT t.id,t.sku,t.name,i.base_qty,u.symbol,t.inventory_mode,i.version,
	i.base_qty <= t.minimum_base_qty, i.value_rp
	FROM products t JOIN inventories i ON i.product_id=t.id JOIN units u ON u.id=t.base_unit_id`

// Balances menjalankan query saldo dan melengkapi bucket fisiknya.
func Balances(ctx context.Context, q db.Querier, suffix string, args []any, withCost bool) ([]Balance, error) {
	rows, err := q.Query(ctx, balanceQuery+suffix, args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (b Balance, err error) {
		var value num.Money
		if err = r.Scan(&b.ProductID, &b.SKU, &b.Name, &b.BaseQty, &b.BaseUnit, &b.InventoryMode, &b.Version, &b.LowStock, &value); err != nil {
			return b, err
		}
		b.Buckets = []Bucket{}
		if withCost {
			b.ValueRp = &value
			if b.BaseQty.IsPositive() {
				average := decimal.NewFromInt(int64(value)).DivRound(b.BaseQty.Decimal, 6).String()
				b.AverageCostPerBase = &average
			}
		}
		return b, nil
	})
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(out))
	for i, b := range out {
		ids[i] = b.ProductID
	}
	rows, err = q.Query(ctx, `SELECT pu.product_id,pu.id,u.name,coalesce(b.quantity,0)
		FROM product_units pu JOIN products p ON p.id=pu.product_id AND p.inventory_mode='PACKAGED'
		JOIN units u ON u.id=pu.unit_id LEFT JOIN inventory_buckets b ON b.product_unit_id=pu.id
		WHERE pu.product_id=ANY($1) ORDER BY pu.factor DESC, pu.id`, ids)
	if err != nil {
		return nil, err
	}
	var product uuid.UUID
	var bucket Bucket
	_, err = pgx.ForEachRow(rows, []any{&product, &bucket.ProductUnitID, &bucket.UnitName, &bucket.Quantity}, func() error {
		i := slices.Index(ids, product)
		out[i].Buckets = append(out[i].Buckets, bucket)
		return nil
	})
	return out, err
}

func readOnly(c *gin.Context, d httpx.Deps, fn func(pgx.Tx) error) error {
	return db.InTx(c.Request.Context(), d.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}

// @Summary  Saldo stok
// @Tags     inventory
// @Produce  json
// @Param    search    query    string false "Nama atau SKU"
// @Param    low_stock query    bool   false "Hanya di bawah atau sama dengan minimum"
// @Param    product_id query   []string false "Batasi ke produk tertentu (maks 100)" collectionFormat(multi)
// @Param    cursor    query    string false "Cursor"
// @Param    limit     query    int    false "1-100"
// @Success  200       {object} object{data=[]Balance,meta=httpx.Meta}
// @Router   /api/v1/inventory [get]
func (h *handler) list(c *gin.Context) {
	parts, limit, err := httpx.Page(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	filter := &db.Filter{}
	if raw := c.QueryArray("product_id"); len(raw) > 0 {
		ids, err := productIDs(raw)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		filter.Add("t.id = ANY(?)", ids)
	}
	if search := c.Query("search"); search != "" {
		filter.Add("(t.name ILIKE ? OR t.sku ILIKE ?)", db.Like(search))
	}
	if c.Query("low_stock") == "true" {
		filter.Raw("t.is_active AND i.base_qty <= t.minimum_base_qty")
	}
	if parts != nil {
		id, err := uuid.Parse(parts[len(parts)-1])
		if err != nil || len(parts) != 2 {
			httpx.Fail(c, httpx.BadCursor())
			return
		}
		n := len(filter.Args)
		filter.Args = append(filter.Args, parts[0], id)
		filter.Raw(fmt.Sprintf("(lower(t.name), t.id) > (lower($%d), $%d)", n+1, n+2))
	}
	var items []Balance
	err = readOnly(c, h.d, func(tx pgx.Tx) error {
		args := append(slices.Clone(filter.Args), limit+1)
		items, err = Balances(c.Request.Context(), tx,
			fmt.Sprintf("%s ORDER BY lower(t.name), t.id LIMIT $%d", filter.Where(), len(args)), args, auth.From(c).Has("reports.cost"))
		return err
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var next *string
	if len(items) > limit {
		items = items[:limit]
		cursor := httpx.EncodeCursor(c, items[limit-1].Name, items[limit-1].ProductID.String())
		next = &cursor
	}
	httpx.List(c, items, next, limit)
}

// @Summary  Saldo dan kemasan fisik satu produk
// @Tags     inventory
// @Produce  json
// @Param    productId path     string true "ID produk"
// @Success  200       {object} object{data=Balance}
// @Failure  404       {object} httpx.ErrorEnvelope
// @Router   /api/v1/inventory/{productId} [get]
func (h *handler) detail(c *gin.Context) {
	id, err := httpx.ID(c, "productId")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var items []Balance
	err = readOnly(c, h.d, func(tx pgx.Tx) error {
		items, err = Balances(c.Request.Context(), tx, ` WHERE t.id=$1`, []any{id}, auth.From(c).Has("reports.cost"))
		return err
	})
	if err == nil && len(items) == 0 {
		err = httpx.NotFound()
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusOK, items[0])
}

type MovementView struct {
	ID            uuid.UUID  `json:"id"`
	SourceType    string     `json:"source_type"`
	SourceID      uuid.UUID  `json:"source_id"`
	SourceItemID  uuid.UUID  `json:"source_item_id"`
	Kind          string     `json:"kind"`
	ProductUnitID uuid.UUID  `json:"product_unit_id"`
	BaseDelta     string     `json:"base_delta"`
	BucketDelta   *string    `json:"bucket_delta"`
	QtyAfter      num.Qty    `json:"qty_after"`
	SequenceNo    int64      `json:"sequence_no,string"`
	CreatedAt     time.Time  `json:"created_at"`
	ValueDeltaRp  *string    `json:"value_delta_rp,omitempty"`
	ValueAfterRp  *num.Money `json:"value_after_rp,omitempty"`
}

// @Summary  Kartu stok, terbaru dulu
// @Tags     inventory
// @Produce  json
// @Param    productId path     string true  "ID produk"
// @Param    cursor    query    string false "Cursor"
// @Param    limit     query    int    false "1-100"
// @Success  200       {object} object{data=[]MovementView,meta=httpx.Meta}
// @Router   /api/v1/inventory/{productId}/movements [get]
func (h *handler) movements(c *gin.Context) {
	id, err := httpx.ID(c, "productId")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	parts, limit, err := httpx.Page(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	before := int64(1<<63 - 1)
	if parts != nil {
		if before, err = strconv.ParseInt(parts[0], 10, 64); err != nil {
			httpx.Fail(c, httpx.BadCursor())
			return
		}
	}
	withCost := auth.From(c).Has("reports.cost")
	rows, err := h.d.Pool.Query(c.Request.Context(), `SELECT id,source_type,source_id,source_item_id,movement_kind,product_unit_id,
		base_delta::numeric(20,6),bucket_delta,qty_after,sequence_no,created_at,value_delta_rp,value_after_rp
		FROM stock_movements WHERE product_id=$1 AND sequence_no < $2 ORDER BY sequence_no DESC LIMIT $3`, id, before, limit+1)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (m MovementView, err error) {
		var base decimal.Decimal
		var bucket *int64
		var delta int64
		var after num.Money
		err = r.Scan(&m.ID, &m.SourceType, &m.SourceID, &m.SourceItemID, &m.Kind, &m.ProductUnitID,
			&base, &bucket, &m.QtyAfter, &m.SequenceNo, &m.CreatedAt, &delta, &after)
		m.BaseDelta = base.String()
		if bucket != nil {
			text := strconv.FormatInt(*bucket, 10)
			m.BucketDelta = &text
		}
		if withCost {
			text := strconv.FormatInt(delta, 10)
			m.ValueDeltaRp, m.ValueAfterRp = &text, &after
		}
		return m, err
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var next *string
	if len(items) > limit {
		items = items[:limit]
		cursor := httpx.EncodeCursor(c, strconv.FormatInt(items[limit-1].SequenceNo, 10))
		next = &cursor
	}
	httpx.List(c, items, next, limit)
}

func productIDs(raw []string) ([]uuid.UUID, error) {
	if len(raw) > maxLines {
		return nil, httpx.Invalid("product_id", "maksimal 100")
	}
	ids := make([]uuid.UUID, len(raw))
	for i, value := range raw {
		id, err := uuid.Parse(value)
		if err != nil {
			return nil, httpx.Invalid("product_id", "bukan UUID")
		}
		ids[i] = id
	}
	return ids, nil
}
