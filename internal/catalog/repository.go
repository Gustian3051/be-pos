package catalog

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct{ db *pgxpool.Pool }

var ErrProductInUse = errors.New("product has transaction history")

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

func (r *Repository) ListCategories(ctx context.Context, storeID string) ([]Category, error) {
	rows, err := r.db.Query(ctx, `SELECT id,name,status,version,created_at,updated_at FROM categories WHERE store_id=$1 ORDER BY name`, storeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Category{}
	for rows.Next() {
		var v Category
		if err = rows.Scan(&v.ID, &v.Name, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *Repository) CreateCategory(ctx context.Context, storeID, name string) (Category, error) {
	var v Category
	err := r.db.QueryRow(ctx, `INSERT INTO categories(store_id,name) VALUES($1,$2) RETURNING id,name,status,version,created_at,updated_at`, storeID, strings.TrimSpace(name)).Scan(&v.ID, &v.Name, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt)
	return v, err
}
func (r *Repository) UpdateCategory(ctx context.Context, storeID, id, name, status string, version int64) (Category, error) {
	var v Category
	err := r.db.QueryRow(ctx, `UPDATE categories SET name=$3,status=$4 WHERE id=$1 AND store_id=$2 AND version=$5 RETURNING id,name,status,version,created_at,updated_at`, id, storeID, strings.TrimSpace(name), status, version).Scan(&v.ID, &v.Name, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt)
	return v, err
}

func (r *Repository) ListUnits(ctx context.Context, storeID string) ([]Unit, error) {
	rows, err := r.db.Query(ctx, `SELECT id,code,name,allows_fraction FROM units WHERE store_id=$1 ORDER BY name`, storeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Unit{}
	for rows.Next() {
		var v Unit
		if err = rows.Scan(&v.ID, &v.Code, &v.Name, &v.AllowsFraction); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *Repository) CreateUnit(ctx context.Context, storeID, code, name string, fraction bool) (Unit, error) {
	var v Unit
	err := r.db.QueryRow(ctx, `INSERT INTO units(store_id,code,name,allows_fraction) VALUES($1,upper($2),$3,$4) RETURNING id,code,name,allows_fraction`, storeID, code, name, fraction).Scan(&v.ID, &v.Code, &v.Name, &v.AllowsFraction)
	return v, err
}

func (r *Repository) CreateProduct(ctx context.Context, storeID string, in ProductInput) (Product, error) {
	var v Product
	err := r.db.QueryRow(ctx, `INSERT INTO products(store_id,category_id,primary_supplier_id,base_unit_id,sku,barcode,name,brand,minimum_stock_milli,track_batch) VALUES($1,$2,$3,$4,$5,NULLIF($6,''),$7,$8,$9,$10) RETURNING id,category_id,primary_supplier_id,base_unit_id,sku,barcode,name,brand,minimum_stock_milli,track_batch,status,version,created_at,updated_at`, storeID, in.CategoryID, in.PrimarySupplierID, in.BaseUnitID, in.SKU, stringValue(in.Barcode), in.Name, in.Brand, in.MinimumStockMilli, in.TrackBatch).Scan(&v.ID, &v.CategoryID, &v.PrimarySupplierID, &v.BaseUnitID, &v.SKU, &v.Barcode, &v.Name, &v.Brand, &v.MinimumStockMilli, &v.TrackBatch, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt)
	if err == nil {
		_, _ = r.db.Exec(ctx, `INSERT INTO product_costs(product_id) VALUES($1) ON CONFLICT DO NOTHING`, v.ID)
	}
	return v, err
}
func (r *Repository) GetProduct(ctx context.Context, storeID, id string) (Product, error) {
	var v Product
	err := r.db.QueryRow(ctx, `SELECT id,category_id,primary_supplier_id,base_unit_id,sku,barcode,name,brand,minimum_stock_milli,track_batch,status,version,created_at,updated_at FROM products WHERE id=$1 AND store_id=$2`, id, storeID).Scan(&v.ID, &v.CategoryID, &v.PrimarySupplierID, &v.BaseUnitID, &v.SKU, &v.Barcode, &v.Name, &v.Brand, &v.MinimumStockMilli, &v.TrackBatch, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt)
	return v, err
}
func (r *Repository) ListProducts(ctx context.Context, storeID, query, status string, limit, offset int) ([]Product, error) {
	rows, err := r.db.Query(ctx, `SELECT id,category_id,primary_supplier_id,base_unit_id,sku,barcode,name,brand,minimum_stock_milli,track_batch,status,version,created_at,updated_at FROM products WHERE store_id=$1 AND ($2='' OR name ILIKE '%'||$2||'%' OR sku ILIKE '%'||$2||'%' OR barcode=$2) AND ($3='' OR status=$3) ORDER BY name LIMIT $4 OFFSET $5`, storeID, query, status, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Product{}
	for rows.Next() {
		var v Product
		if err = rows.Scan(&v.ID, &v.CategoryID, &v.PrimarySupplierID, &v.BaseUnitID, &v.SKU, &v.Barcode, &v.Name, &v.Brand, &v.MinimumStockMilli, &v.TrackBatch, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *Repository) UpdateProduct(ctx context.Context, storeID, id string, in ProductInput, status string, version int64) (Product, error) {
	var v Product
	err := r.db.QueryRow(ctx, `UPDATE products SET category_id=$3,primary_supplier_id=$4,base_unit_id=$5,sku=$6,barcode=NULLIF($7,''),name=$8,brand=$9,minimum_stock_milli=$10,track_batch=$11,status=$12 WHERE id=$1 AND store_id=$2 AND version=$13 RETURNING id,category_id,primary_supplier_id,base_unit_id,sku,barcode,name,brand,minimum_stock_milli,track_batch,status,version,created_at,updated_at`, id, storeID, in.CategoryID, in.PrimarySupplierID, in.BaseUnitID, in.SKU, stringValue(in.Barcode), in.Name, in.Brand, in.MinimumStockMilli, in.TrackBatch, status, version).Scan(&v.ID, &v.CategoryID, &v.PrimarySupplierID, &v.BaseUnitID, &v.SKU, &v.Barcode, &v.Name, &v.Brand, &v.MinimumStockMilli, &v.TrackBatch, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt)
	return v, err
}

func (r *Repository) DeleteProduct(ctx context.Context, storeID, id string) error {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var exists bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM products WHERE id=$1 AND store_id=$2)`, id, storeID).Scan(&exists)
	if err != nil {
		return err
	}
	if !exists {
		return pgx.ErrNoRows
	}

	var used bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM sale_items WHERE product_id=$1
		UNION ALL SELECT 1 FROM purchase_items WHERE product_id=$1
		UNION ALL SELECT 1 FROM stock_batches WHERE product_id=$1
		UNION ALL SELECT 1 FROM stock_movements WHERE product_id=$1
		UNION ALL SELECT 1 FROM stock_opname_items WHERE product_id=$1
		UNION ALL SELECT 1 FROM return_items WHERE product_id=$1
	)`, id).Scan(&used)
	if err != nil {
		return err
	}
	if used {
		return ErrProductInUse
	}

	if _, err = tx.Exec(ctx, `DELETE FROM price_rules WHERE product_unit_id IN (SELECT id FROM product_units WHERE product_id=$1)`, id); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM product_units WHERE product_id=$1`, id); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM product_costs WHERE product_id=$1`, id); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM products WHERE id=$1 AND store_id=$2`, id, storeID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	return tx.Commit(ctx)
}

func (r *Repository) AddProductUnit(ctx context.Context, storeID, productID string, in ProductUnitInput) (ProductUnit, error) {
	var v ProductUnit
	err := r.db.QueryRow(ctx, `INSERT INTO product_units(product_id,unit_id,conversion_factor_milli,sale_price,purchase_price,is_default_sale) SELECT p.id,$3,$4,$5,$6,$7 FROM products p WHERE p.id=$1 AND p.store_id=$2 RETURNING id,product_id,unit_id,conversion_factor_milli,sale_price,purchase_price,is_default_sale,version`, productID, storeID, in.UnitID, in.ConversionFactorMilli, in.SalePrice, in.PurchasePrice, in.IsDefaultSale).Scan(&v.ID, &v.ProductID, &v.UnitID, &v.ConversionFactorMilli, &v.SalePrice, &v.PurchasePrice, &v.IsDefaultSale, &v.Version)
	if err != nil {
		return v, err
	}
	err = r.db.QueryRow(ctx, `SELECT code,name FROM units WHERE id=$1`, v.UnitID).Scan(&v.UnitCode, &v.UnitName)
	return v, err
}
func (r *Repository) ListProductUnits(ctx context.Context, storeID, productID string) ([]ProductUnit, error) {
	rows, err := r.db.Query(ctx, `SELECT pu.id,pu.product_id,pu.unit_id,u.code,u.name,pu.conversion_factor_milli,pu.sale_price,pu.purchase_price,pu.is_default_sale,pu.version FROM product_units pu JOIN products p ON p.id=pu.product_id JOIN units u ON u.id=pu.unit_id WHERE pu.product_id=$1 AND p.store_id=$2 ORDER BY pu.conversion_factor_milli`, productID, storeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProductUnit{}
	for rows.Next() {
		var v ProductUnit
		if err = rows.Scan(&v.ID, &v.ProductID, &v.UnitID, &v.UnitCode, &v.UnitName, &v.ConversionFactorMilli, &v.SalePrice, &v.PurchasePrice, &v.IsDefaultSale, &v.Version); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *Repository) AddPriceRule(ctx context.Context, storeID, productUnitID string, in PriceRuleInput) (PriceRule, error) {
	var v PriceRule
	err := r.db.QueryRow(ctx, `INSERT INTO price_rules(product_unit_id,minimum_quantity_milli,price,effective_from,effective_until) SELECT pu.id,$3,$4,COALESCE(NULLIF($5,'0001-01-01 00:00:00+00'::timestamptz),now()),$6 FROM product_units pu JOIN products p ON p.id=pu.product_id WHERE pu.id=$1 AND p.store_id=$2 RETURNING id,product_unit_id,minimum_quantity_milli,price,effective_from,effective_until`, productUnitID, storeID, in.MinimumQuantityMilli, in.Price, in.EffectiveFrom, in.EffectiveUntil).Scan(&v.ID, &v.ProductUnitID, &v.MinimumQuantityMilli, &v.Price, &v.EffectiveFrom, &v.EffectiveUntil)
	return v, err
}

func (r *Repository) ListPriceRules(ctx context.Context, storeID, productUnitID string) ([]PriceRule, error) {
	rows, err := r.db.Query(ctx, `SELECT pr.id,pr.product_unit_id,pr.minimum_quantity_milli,pr.price,pr.effective_from,pr.effective_until FROM price_rules pr JOIN product_units pu ON pu.id=pr.product_unit_id JOIN products p ON p.id=pu.product_id WHERE pr.product_unit_id=$1 AND p.store_id=$2 ORDER BY pr.effective_from DESC,pr.minimum_quantity_milli`, productUnitID, storeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PriceRule{}
	for rows.Next() {
		var v PriceRule
		if err = rows.Scan(&v.ID, &v.ProductUnitID, &v.MinimumQuantityMilli, &v.Price, &v.EffectiveFrom, &v.EffectiveUntil); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

var _ = pgx.ErrNoRows
