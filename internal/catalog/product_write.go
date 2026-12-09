package catalog

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/compliance"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
	"github.com/pos/backend/internal/settings"
)

type ProductUnitInput struct {
	UnitID                  uuid.UUID  `json:"unit_id"`
	Factor                  num.Qty    `json:"factor"`
	QuantityStep            num.Qty    `json:"quantity_step"`
	SellingPriceRp          *num.Money `json:"selling_price_rp"`
	IsSellable              bool       `json:"is_sellable"`
	IsPurchasable           bool       `json:"is_purchasable"`
	IsActive                *bool      `json:"is_active"`
	Barcodes                []string   `json:"barcodes"`
	RestrictedPackagingCode *string    `json:"restricted_packaging_code"`
}

type PackagingEdgeInput struct {
	ParentUnitID uuid.UUID `json:"parent_unit_id"`
	ChildUnitID  uuid.UUID `json:"child_unit_id"`
	ChildCount   int64     `json:"child_count,string"`
}

type UnitConfigurationRequest struct {
	BaseUnitID     uuid.UUID            `json:"base_unit_id"`
	InventoryMode  string               `json:"inventory_mode"`
	Units          []ProductUnitInput   `json:"units"`
	PackagingEdges []PackagingEdgeInput `json:"packaging_edges"`
}

type CreateProductRequest struct {
	SKU            string               `json:"sku"`
	Name           string               `json:"name"`
	CategoryID     uuid.UUID            `json:"category_id"`
	BrandID        *uuid.UUID           `json:"brand_id"`
	BaseUnitID     uuid.UUID            `json:"base_unit_id"`
	InventoryMode  string               `json:"inventory_mode"`
	MinimumBaseQty num.Qty              `json:"minimum_base_qty"`
	IsActive       *bool                `json:"is_active"`
	Units          []ProductUnitInput   `json:"units"`
	PackagingEdges []PackagingEdgeInput `json:"packaging_edges"`
}

func (r CreateProductRequest) configuration() UnitConfigurationRequest {
	return UnitConfigurationRequest{r.BaseUnitID, r.InventoryMode, r.Units, r.PackagingEdges}
}

func categoryClass(ctx context.Context, tx pgx.Tx, id uuid.UUID) (string, error) {
	var class string
	err := tx.QueryRow(ctx, `SELECT regulatory_class FROM categories WHERE id=$1 AND is_active`, id).Scan(&class)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", httpx.Invalid("category_id", "kategori tidak ada atau nonaktif")
	}
	return class, err
}

func requireBrand(ctx context.Context, tx pgx.Tx, id *uuid.UUID) error {
	if id == nil {
		return nil
	}
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM brands WHERE id=$1 AND is_active)`, *id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return httpx.Invalid("brand_id", "merek tidak ada atau nonaktif")
	}
	return nil
}

// validateConfiguration mengambil dimensi unit master lalu memeriksa graph.
func validateConfiguration(ctx context.Context, tx pgx.Tx, in UnitConfigurationRequest) error {
	ids := make([]uuid.UUID, len(in.Units))
	for i, u := range in.Units {
		ids[i] = u.UnitID
	}
	dimensions := map[uuid.UUID]string{}
	rows, err := tx.Query(ctx, `SELECT id,dimension FROM units WHERE id=ANY($1) AND is_active FOR SHARE`, ids)
	if err != nil {
		return err
	}
	var id uuid.UUID
	var dimension string
	if _, err := pgx.ForEachRow(rows, []any{&id, &dimension}, func() error {
		dimensions[id] = dimension
		return nil
	}); err != nil {
		return err
	}
	specs := make([]UnitSpec, len(in.Units))
	for i, u := range in.Units {
		if dimensions[u.UnitID] == "" {
			return httpx.Invalid("units", "unit master tidak ada atau nonaktif")
		}
		specs[i] = UnitSpec{UnitID: u.UnitID, Factor: u.Factor, Step: u.QuantityStep, Dimension: dimensions[u.UnitID]}
	}
	edges := make([]EdgeSpec, len(in.PackagingEdges))
	for i, e := range in.PackagingEdges {
		edges[i] = EdgeSpec{e.ParentUnitID, e.ChildUnitID, e.ChildCount}
	}
	return ValidateGraph(in.InventoryMode, in.BaseUnitID, specs, edges)
}

// insertUnit menambah unit baru. Harga butuh pricing.write dan kode kemasan
// butuh compliance.write; tanpa izin keduanya diabaikan (spec 5.4).
func insertUnit(ctx context.Context, tx pgx.Tx, d httpx.Deps, actor auth.Actor, productID uuid.UUID, class string, in ProductUnitInput) (uuid.UUID, error) {
	var price *num.Money
	if in.SellingPriceRp != nil && actor.Has("pricing.write") {
		if *in.SellingPriceRp <= 0 {
			return uuid.Nil, httpx.Invalid("selling_price_rp", "harga harus lebih dari 0")
		}
		price = in.SellingPriceRp
	}
	var code *string
	if actor.Has("compliance.write") && compliance.Restricted(class) {
		var err error
		if code, err = normalizeCode(in.RestrictedPackagingCode); err != nil {
			return uuid.Nil, err
		}
	}
	id := uuid.New()
	version := 0
	if price != nil {
		version = 1
	}
	if _, err := tx.Exec(ctx, `INSERT INTO product_units(id,product_id,unit_id,factor,quantity_step,selling_price_rp,
		price_version,is_sellable,restricted_packaging_code,is_purchasable,is_active) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		id, productID, in.UnitID, in.Factor, in.QuantityStep, price, version, canSell(in.IsSellable, price, class, code),
		code, in.IsPurchasable, in.IsActive == nil || *in.IsActive); err != nil {
		return uuid.Nil, err
	}
	if price != nil {
		if _, err := tx.Exec(ctx, `INSERT INTO product_price_history(product_unit_id,price_version,new_price_rp,changed_by,changed_at,reason)
			VALUES($1,1,$2,$3,$4,'harga awal')`, id, price, actor.UserID, d.Clock.Now()); err != nil {
			return uuid.Nil, err
		}
	}
	for _, raw := range in.Barcodes {
		if err := insertBarcode(ctx, tx, uuid.New(), id, raw); err != nil {
			return uuid.Nil, err
		}
	}
	return id, nil
}

func insertBarcode(ctx context.Context, tx pgx.Tx, id, productUnitID uuid.UUID, raw string) error {
	code, err := normalizeBarcode(raw)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO product_barcodes(id,product_unit_id,barcode) VALUES($1,$2,$3)`, id, productUnitID, code)
	if db.IsUnique(err, "product_barcodes_barcode_key") {
		return httpx.Conflict("DUPLICATE_BARCODE", "Barcode sudah dipakai.", httpx.Detail{Field: "barcode", Reason: code})
	}
	return err
}

func insertEdges(ctx context.Context, tx pgx.Tx, productID uuid.UUID, units map[uuid.UUID]uuid.UUID, edges []PackagingEdgeInput) error {
	for _, e := range edges {
		if _, err := tx.Exec(ctx, `INSERT INTO packaging_edges(parent_product_unit_id,product_id,child_product_unit_id,child_count)
			VALUES($1,$2,$3,$4)`, units[e.ParentUnitID], productID, units[e.ChildUnitID], e.ChildCount); err != nil {
			return err
		}
	}
	return nil
}

func duplicateSKU(err error) error {
	if db.IsUnique(err, "products_sku_key") {
		return httpx.Conflict("DUPLICATE_SKU", "SKU sudah dipakai.")
	}
	return err
}

func (h *handler) respondProduct(c *gin.Context, status int, p Product, err error) {
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.SetETag(c, p.Version)
	httpx.Data(c, status, p)
}

// @Summary     Buat produk beserta unit, kemasan, harga dan barcode
// @Description selling_price_rp diabaikan tanpa pricing.write; restricted_packaging_code diabaikan tanpa compliance.write.
// @Tags        catalog
// @Accept      json
// @Produce     json
// @Param       body body     CreateProductRequest true "Produk"
// @Success     201  {object} object{data=Product}
// @Failure     409  {object} httpx.ErrorEnvelope
// @Failure     422  {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/products [post]
func (h *handler) createProduct(c *gin.Context) {
	var in CreateProductRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	sku, err := httpx.Text("sku", in.SKU, 64)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	name, err := httpx.Text("name", in.Name, 160)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := auth.From(c)
	id := uuid.New()
	var out Product
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		in.SKU, in.Name = sku, name
		if err := createTx(ctx, tx, h.d, actor, id, in); err != nil {
			return err
		}
		if out, err = loadProduct(ctx, tx, id); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "product.create", EntityType: "product", EntityID: &id, After: out})
	})
	h.respondProduct(c, http.StatusCreated, out, err)
}

// @Summary  Detail produk
// @Tags     catalog
// @Produce  json
// @Param    id  path     string true "ID"
// @Success  200 {object} object{data=Product}
// @Failure  404 {object} httpx.ErrorEnvelope
// @Router   /api/v1/products/{id} [get]
func (h *handler) getProduct(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var out Product
	err = db.InTx(c.Request.Context(), h.d.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		out, err = loadProduct(c.Request.Context(), tx, id)
		return err
	})
	h.respondProduct(c, http.StatusOK, out, err)
}

// lockProduct mengunci baris produk; ia menjadi penjaga unit, harga dan stok.
func lockProduct(ctx context.Context, tx pgx.Tx, id uuid.UUID, version int64) error {
	var current int64
	err := tx.QueryRow(ctx, `SELECT version FROM products WHERE id=$1 FOR UPDATE`, id).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.NotFound()
	}
	if err == nil && current != version {
		return httpx.VersionMismatch()
	}
	return err
}

// hasHistory: sudah ada mutasi stok, sehingga struktur unit dan SKU terkunci.
func hasHistory(ctx context.Context, q db.Querier, productID uuid.UUID) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM stock_movements WHERE product_id=$1)`, productID).Scan(&ok)
	return ok, err
}

type PatchProductRequest struct {
	SKU            *string             `json:"sku"`
	Name           *string             `json:"name"`
	CategoryID     *uuid.UUID          `json:"category_id"`
	BrandID        nullable[uuid.UUID] `json:"brand_id" swaggertype:"string"`
	MinimumBaseQty *num.Qty            `json:"minimum_base_qty"`
	IsActive       *bool               `json:"is_active"`
}

// @Summary     Ubah metadata produk
// @Description Pindah kategori yang mengubah klasifikasi butuh compliance.write. SKU terkunci setelah ada mutasi stok.
// @Tags        catalog
// @Accept      json
// @Produce     json
// @Param       id       path     string              true "ID"
// @Param       If-Match header   string              true "Versi produk"
// @Param       body     body     PatchProductRequest true "Perubahan"
// @Success     200      {object} object{data=Product}
// @Failure     403      {object} httpx.ErrorEnvelope
// @Failure     412      {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/products/{id} [patch]
func (h *handler) patchProduct(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	version, err := httpx.IfMatch(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in PatchProductRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := auth.From(c)
	var out Product
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		// Perubahan klasifikasi menunggu transaksi penjualan yang berjalan.
		if _, err := settings.LockPolicy(ctx, tx, in.CategoryID != nil); err != nil {
			return err
		}
		if err := lockProduct(ctx, tx, id, version); err != nil {
			return err
		}
		before, err := loadProduct(ctx, tx, id)
		if err != nil {
			return err
		}
		next := before
		if in.SKU != nil {
			if next.SKU, err = httpx.Text("sku", *in.SKU, 64); err != nil {
				return err
			}
		}
		if in.Name != nil {
			if next.Name, err = httpx.Text("name", *in.Name, 160); err != nil {
				return err
			}
		}
		if next.SKU != before.SKU {
			history, err := hasHistory(ctx, tx, id)
			if err != nil {
				return err
			}
			if history {
				return httpx.Conflict("SKU_IMMUTABLE", "SKU tidak bisa diubah setelah ada mutasi stok.")
			}
		}
		class := before.RegulatoryClass
		if in.CategoryID != nil && *in.CategoryID != before.CategoryID {
			next.CategoryID = *in.CategoryID
			if class, err = categoryClass(ctx, tx, next.CategoryID); err != nil {
				return err
			}
			if class != before.RegulatoryClass && !actor.Has("compliance.write") {
				return httpx.Forbidden()
			}
		}
		if in.BrandID.Set {
			next.BrandID = in.BrandID.Value
			if err := requireBrand(ctx, tx, next.BrandID); err != nil {
				return err
			}
		}
		if in.MinimumBaseQty != nil {
			next.MinimumBaseQty = *in.MinimumBaseQty
		}
		if in.IsActive != nil {
			next.IsActive = *in.IsActive
		}
		if _, err := tx.Exec(ctx, `UPDATE products SET sku=$2,name=$3,category_id=$4,brand_id=$5,minimum_base_qty=$6,is_active=$7,
			version=version+1 WHERE id=$1`, id, next.SKU, next.Name, next.CategoryID, next.BrandID, next.MinimumBaseQty, next.IsActive); err != nil {
			return duplicateSKU(err)
		}
		if class != before.RegulatoryClass {
			if err := disableProhibited(ctx, tx, []uuid.UUID{id}, class); err != nil {
				return err
			}
		}
		if out, err = loadProduct(ctx, tx, id); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "product.update", EntityType: "product", EntityID: &id, Before: before, After: out})
	})
	h.respondProduct(c, http.StatusOK, out, err)
}

// CreateTx membuat produk beserta satuan, kemasan, harga dan barcode di dalam
// transaksi pemanggil. SKU dan nama sudah divalidasi; audit tugas pemanggil.
func CreateTx(ctx context.Context, tx pgx.Tx, d httpx.Deps, actor auth.Actor, in CreateProductRequest) (uuid.UUID, error) {
	id := uuid.New()
	return id, createTx(ctx, tx, d, actor, id, in)
}

func createTx(ctx context.Context, tx pgx.Tx, d httpx.Deps, actor auth.Actor, id uuid.UUID, in CreateProductRequest) error {
	if _, err := settings.LockPolicy(ctx, tx, false); err != nil {
		return err
	}
	class, err := categoryClass(ctx, tx, in.CategoryID)
	if err != nil {
		return err
	}
	if err := requireBrand(ctx, tx, in.BrandID); err != nil {
		return err
	}
	if err := validateConfiguration(ctx, tx, in.configuration()); err != nil {
		return err
	}
	if in.InventoryMode == "RECIPE" {
		for _, u := range in.Units {
			if u.IsPurchasable {
				return httpx.Invalid("is_purchasable", "unit produk RECIPE tidak bisa dibeli")
			}
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO products(id,sku,name,category_id,brand_id,base_unit_id,inventory_mode,minimum_base_qty,is_active)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, in.SKU, in.Name, in.CategoryID, in.BrandID, in.BaseUnitID, in.InventoryMode,
		in.MinimumBaseQty, in.IsActive == nil || *in.IsActive); err != nil {
		return duplicateSKU(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO inventories(product_id) VALUES($1)`, id); err != nil {
		return err
	}
	units := map[uuid.UUID]uuid.UUID{}
	for _, u := range in.Units {
		if units[u.UnitID], err = insertUnit(ctx, tx, d, actor, id, class, u); err != nil {
			return err
		}
	}
	return insertEdges(ctx, tx, id, units, in.PackagingEdges)
}

// NormalizeBarcode adalah aturan barcode yang sama untuk layar dan impor.
func NormalizeBarcode(raw string) (string, error) { return normalizeBarcode(raw) }
