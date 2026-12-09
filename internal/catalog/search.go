package catalog

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/compliance"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

var itoa = strconv.Itoa

// sellableUnits menyisakan unit yang boleh ditawarkan di layar jual.
func sellableUnits(p Product) []ProductUnit {
	return slices.DeleteFunc(slices.Clone(p.Units), func(u ProductUnit) bool {
		return !u.IsActive || !u.IsSellable || !compliance.UnitAllowed(p.RegulatoryClass, u.RestrictedPackagingCode)
	})
}

// Unit terlarang tidak pernah berstatus is_sellable, jadi cukup memeriksa flag.
const sellableCondition = `t.is_active AND EXISTS (
	SELECT 1 FROM product_units pu WHERE pu.product_id=t.id AND pu.is_active AND pu.is_sellable)`

// @Summary  Cari dan daftar produk
// @Tags     catalog
// @Produce  json
// @Param    search      query    string false "Nama atau SKU (mengandung), atau barcode persis"
// @Param    category_id query    string false "Kategori"
// @Param    brand_id    query    string false "Merek"
// @Param    sellable    query    bool   false "Hanya yang bisa dijual"
// @Param    cursor      query    string false "Cursor"
// @Param    limit       query    int    false "1-100"
// @Success  200         {object} object{data=[]Product,meta=httpx.Meta}
// @Router   /api/v1/products [get]
func (h *handler) listProducts(c *gin.Context) {
	filter := &db.Filter{}
	if search := strings.TrimSpace(c.Query("search")); search != "" {
		filter.Args = append(filter.Args, db.Like(search), search)
		filter.Raw(`(t.name ILIKE $1 OR t.sku ILIKE $1 OR EXISTS (SELECT 1 FROM product_units pu
			JOIN product_barcodes b ON b.product_unit_id=pu.id WHERE pu.product_id=t.id AND b.is_active AND b.barcode=$2))`)
	}
	for _, column := range []string{"category_id", "brand_id"} {
		if raw := c.Query(column); raw != "" {
			id, err := uuid.Parse(raw)
			if err != nil {
				httpx.Fail(c, httpx.Invalid(column, "bukan UUID"))
				return
			}
			filter.Add("t."+column+" = ?", id)
		}
	}
	sellable := c.Query("sellable") == "true"
	if sellable {
		filter.Raw(sellableCondition)
	}
	type row struct {
		id   uuid.UUID
		name string
	}
	parts, limit, err := httpx.Page(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if parts != nil {
		var id uuid.UUID
		if len(parts) != 2 {
			err = httpx.BadCursor()
		} else if id, err = uuid.Parse(parts[1]); err != nil {
			err = httpx.BadCursor()
		}
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		n := len(filter.Args)
		filter.Args = append(filter.Args, parts[0], id)
		filter.Raw("(lower(t.name), t.id) > (lower($" + itoa(n+1) + "), $" + itoa(n+2) + ")")
	}
	ctx := c.Request.Context()
	var products []Product
	var next *string
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		args := append(slices.Clone(filter.Args), limit+1)
		rows, err := tx.Query(ctx, `SELECT t.id,t.name FROM products t`+filter.Where()+
			` ORDER BY lower(t.name), t.id LIMIT $`+itoa(len(args)), args...)
		if err != nil {
			return err
		}
		found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (v row, err error) {
			err = r.Scan(&v.id, &v.name)
			return v, err
		})
		if err != nil {
			return err
		}
		next = nil
		if len(found) > limit {
			found = found[:limit]
			cursor := httpx.EncodeCursor(c, found[limit-1].name, found[limit-1].id.String())
			next = &cursor
		}
		ids := make([]uuid.UUID, len(found))
		for i, f := range found {
			ids[i] = f.id
		}
		products, err = loadProducts(ctx, tx, ids)
		return err
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if sellable {
		for i := range products {
			products[i].Units = sellableUnits(products[i])
		}
	}
	httpx.List(c, products, next, limit)
}

type LookupResponse struct {
	ProductUnitID uuid.UUID `json:"product_unit_id"`
	Product       Product   `json:"product"`
}

// @Summary  Temukan produk dan unit dari barcode
// @Tags     catalog
// @Produce  json
// @Param    barcode query    string true "Barcode"
// @Success  200     {object} object{data=LookupResponse}
// @Failure  404     {object} httpx.ErrorEnvelope
// @Router   /api/v1/products/lookup [get]
func (h *handler) lookup(c *gin.Context) {
	code, err := normalizeBarcode(c.Query("barcode"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	var out LookupResponse
	var productID uuid.UUID
	err = h.d.Pool.QueryRow(ctx, `SELECT pu.id,pu.product_id FROM product_barcodes b
		JOIN product_units pu ON pu.id=b.product_unit_id WHERE b.barcode=$1 AND b.is_active`, code).Scan(&out.ProductUnitID, &productID)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Fail(c, httpx.NotFound())
		return
	}
	if err == nil {
		out.Product, err = loadProduct(ctx, h.d.Pool, productID)
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusOK, out)
}

// Unit adalah ringkasan product_unit untuk pembelian dan penjualan.
type Unit struct {
	ID            uuid.UUID
	ProductID     uuid.UUID
	SKU           string
	ProductName   string
	UnitName      string
	Symbol        string
	Class         string
	Factor        num.Qty
	Step          num.Qty
	PriceRp       *num.Money
	PriceVersion  int64
	Sellable      bool
	Purchasable   bool
	Active        bool
	ProductActive bool
	PackagingCode *string
	InventoryMode string
}

// UnitsByID membaca unit; id yang tidak ada tidak muncul di hasil.
func UnitsByID(ctx context.Context, q db.Querier, ids []uuid.UUID) (map[uuid.UUID]Unit, error) {
	rows, err := q.Query(ctx, `SELECT pu.id,pu.product_id,p.sku,p.name,u.name,u.symbol,c.regulatory_class,pu.factor,pu.quantity_step,
		pu.selling_price_rp,pu.price_version,pu.is_sellable,pu.is_purchasable,pu.is_active,p.is_active,pu.restricted_packaging_code,p.inventory_mode
		FROM product_units pu JOIN products p ON p.id=pu.product_id JOIN units u ON u.id=pu.unit_id
		JOIN categories c ON c.id=p.category_id WHERE pu.id=ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	units, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Unit])
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]Unit, len(units))
	for _, u := range units {
		out[u.ID] = u
	}
	return out, nil
}
