package catalog

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/compliance"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

type Barcode struct {
	ID       uuid.UUID `json:"id"`
	Barcode  string    `json:"barcode"`
	IsActive bool      `json:"is_active"`
}

// ProductUnit tidak memuat data biaya sehingga aman untuk kasir.
type ProductUnit struct {
	ID                      uuid.UUID  `json:"id"`
	UnitID                  uuid.UUID  `json:"unit_id"`
	UnitName                string     `json:"unit_name"`
	Symbol                  string     `json:"symbol"`
	Factor                  num.Qty    `json:"factor"`
	QuantityStep            num.Qty    `json:"quantity_step"`
	SellingPriceRp          *num.Money `json:"selling_price_rp"`
	PriceVersion            int64      `json:"price_version,string"`
	IsSellable              bool       `json:"is_sellable"`
	IsPurchasable           bool       `json:"is_purchasable"`
	IsActive                bool       `json:"is_active"`
	RestrictedPackagingCode *string    `json:"restricted_packaging_code"`
	Version                 int64      `json:"version,string"`
	Barcodes                []Barcode  `json:"barcodes"`
}

type PackagingEdge struct {
	ParentProductUnitID uuid.UUID `json:"parent_product_unit_id"`
	ChildProductUnitID  uuid.UUID `json:"child_product_unit_id"`
	ChildCount          int64     `json:"child_count,string"`
}

type Product struct {
	ID              uuid.UUID       `json:"id"`
	SKU             string          `json:"sku"`
	Name            string          `json:"name"`
	CategoryID      uuid.UUID       `json:"category_id"`
	BrandID         *uuid.UUID      `json:"brand_id"`
	BaseUnitID      uuid.UUID       `json:"base_unit_id"`
	InventoryMode   string          `json:"inventory_mode"`
	MinimumBaseQty  num.Qty         `json:"minimum_base_qty"`
	IsActive        bool            `json:"is_active"`
	Version         int64           `json:"version,string"`
	RegulatoryClass string          `json:"regulatory_class"`
	Units           []ProductUnit   `json:"units"`
	PackagingEdges  []PackagingEdge `json:"packaging_edges"`
}

// loadProducts membaca agregat produk, urut sesuai ids.
func loadProducts(ctx context.Context, q db.Querier, ids []uuid.UUID) ([]Product, error) {
	byID := make(map[uuid.UUID]*Product, len(ids))
	rows, err := q.Query(ctx, `SELECT p.id,p.sku,p.name,p.category_id,p.brand_id,p.base_unit_id,p.inventory_mode,
		p.minimum_base_qty,p.is_active,p.version,c.regulatory_class
		FROM products p JOIN categories c ON c.id=p.category_id WHERE p.id=ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	var p Product
	if _, err := pgx.ForEachRow(rows, []any{&p.ID, &p.SKU, &p.Name, &p.CategoryID, &p.BrandID, &p.BaseUnitID,
		&p.InventoryMode, &p.MinimumBaseQty, &p.IsActive, &p.Version, &p.RegulatoryClass}, func() error {
		copied := p
		copied.Units, copied.PackagingEdges = []ProductUnit{}, []PackagingEdge{}
		byID[copied.ID] = &copied
		return nil
	}); err != nil {
		return nil, err
	}

	barcodes := map[uuid.UUID][]Barcode{}
	rows, err = q.Query(ctx, `SELECT b.product_unit_id,b.id,b.barcode,b.is_active FROM product_barcodes b
		JOIN product_units pu ON pu.id=b.product_unit_id WHERE pu.product_id=ANY($1) ORDER BY b.barcode`, ids)
	if err != nil {
		return nil, err
	}
	var owner uuid.UUID
	var b Barcode
	if _, err := pgx.ForEachRow(rows, []any{&owner, &b.ID, &b.Barcode, &b.IsActive}, func() error {
		barcodes[owner] = append(barcodes[owner], b)
		return nil
	}); err != nil {
		return nil, err
	}

	rows, err = q.Query(ctx, `SELECT pu.product_id,pu.id,pu.unit_id,u.name,u.symbol,pu.factor,pu.quantity_step,
		pu.selling_price_rp,pu.price_version,pu.is_sellable,pu.is_purchasable,pu.is_active,pu.restricted_packaging_code,pu.version
		FROM product_units pu JOIN units u ON u.id=pu.unit_id WHERE pu.product_id=ANY($1) ORDER BY pu.factor, pu.id`, ids)
	if err != nil {
		return nil, err
	}
	units, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (u struct {
		product uuid.UUID
		unit    ProductUnit
	}, err error) {
		v := &u.unit
		err = r.Scan(&u.product, &v.ID, &v.UnitID, &v.UnitName, &v.Symbol, &v.Factor, &v.QuantityStep, &v.SellingPriceRp,
			&v.PriceVersion, &v.IsSellable, &v.IsPurchasable, &v.IsActive, &v.RestrictedPackagingCode, &v.Version)
		return u, err
	})
	if err != nil {
		return nil, err
	}
	for _, u := range units {
		u.unit.Barcodes = append([]Barcode{}, barcodes[u.unit.ID]...)
		if product := byID[u.product]; product != nil {
			product.Units = append(product.Units, u.unit)
		}
	}

	rows, err = q.Query(ctx, `SELECT e.product_id,e.parent_product_unit_id,e.child_product_unit_id,e.child_count
		FROM packaging_edges e JOIN product_units pu ON pu.id=e.parent_product_unit_id
		WHERE e.product_id=ANY($1) ORDER BY pu.factor DESC, pu.id`, ids)
	if err != nil {
		return nil, err
	}
	var e PackagingEdge
	if _, err := pgx.ForEachRow(rows, []any{&owner, &e.ParentProductUnitID, &e.ChildProductUnitID, &e.ChildCount}, func() error {
		if product := byID[owner]; product != nil {
			product.PackagingEdges = append(product.PackagingEdges, e)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	out := make([]Product, 0, len(ids))
	for _, id := range ids {
		if product := byID[id]; product != nil {
			out = append(out, *product)
		}
	}
	return out, nil
}

func loadProduct(ctx context.Context, q db.Querier, id uuid.UUID) (Product, error) {
	products, err := loadProducts(ctx, q, []uuid.UUID{id})
	if err != nil {
		return Product{}, err
	}
	if len(products) == 0 {
		return Product{}, httpx.NotFound()
	}
	return products[0], nil
}

// normalizeBarcode mempertahankan nol di depan; spasi/CR/LF dari scanner dibuang.
func normalizeBarcode(raw string) (string, error) {
	code := strings.TrimSpace(raw)
	if code == "" || len(code) > 64 || strings.ContainsFunc(code, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return "", httpx.Invalid("barcode", "1 sampai 64 karakter tanpa spasi")
	}
	return code, nil
}

func normalizeCode(code *string) (*string, error) {
	if code == nil || strings.TrimSpace(*code) == "" {
		return nil, nil
	}
	v, err := httpx.Text("restricted_packaging_code", strings.ToUpper(*code), 20)
	return &v, err
}

// canSell: tanpa harga atau kode sah, permintaan menjual disimpan false.
func canSell(requested bool, price *num.Money, class string, code *string) bool {
	return requested && price != nil && compliance.UnitAllowed(class, code)
}

// disableProhibited mematikan penjualan unit yang tidak sah untuk class.
// Unit tetap aktif agar stoknya aman.
func disableProhibited(ctx context.Context, tx pgx.Tx, productIDs []uuid.UUID, class string) error {
	if !compliance.Restricted(class) {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE product_units SET is_sellable=false, version=version+1
		WHERE product_id=ANY($1) AND is_sellable AND NOT (coalesce(restricted_packaging_code,'')=ANY($2))`,
		productIDs, append([]string{}, compliance.AllowedCodes(class)...))
	return err
}

// nullable membedakan field yang tidak dikirim dari field bernilai null.
type nullable[T any] struct {
	Set   bool
	Value *T
}

func (n *nullable[T]) UnmarshalJSON(b []byte) error {
	n.Set = true
	return json.Unmarshal(b, &n.Value)
}

func sortedIDs(ids []uuid.UUID) []uuid.UUID {
	out := slices.Clone(ids)
	slices.SortFunc(out, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return out
}
