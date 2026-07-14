package catalog

import (
	"context"
	"encoding/json"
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
	metadata, _ := json.Marshal(in.Metadata)
	err := r.db.QueryRow(ctx, `INSERT INTO products(store_id,category_id,primary_supplier_id,base_unit_id,sku,barcode,name,brand,product_kind,metadata,minimum_stock_milli,track_batch) VALUES($1,$2,$3,$4,$5,NULLIF($6,''),$7,$8,$9,$10,$11,$12) RETURNING id,category_id,primary_supplier_id,base_unit_id,sku,barcode,name,brand,product_kind,metadata,minimum_stock_milli,track_batch,status,version,created_at,updated_at`, storeID, in.CategoryID, in.PrimarySupplierID, in.BaseUnitID, in.SKU, stringValue(in.Barcode), in.Name, in.Brand, in.ProductKind, string(metadata), in.MinimumStockMilli, in.TrackBatch).Scan(&v.ID, &v.CategoryID, &v.PrimarySupplierID, &v.BaseUnitID, &v.SKU, &v.Barcode, &v.Name, &v.Brand, &v.ProductKind, &v.Metadata, &v.MinimumStockMilli, &v.TrackBatch, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt)
	if err == nil {
		_, _ = r.db.Exec(ctx, `INSERT INTO product_costs(product_id) VALUES($1) ON CONFLICT DO NOTHING`, v.ID)
	}
	return v, err
}
func (r *Repository) GetProduct(ctx context.Context, storeID, id string) (Product, error) {
	var v Product
	err := r.db.QueryRow(ctx, `SELECT p.id,p.category_id,p.primary_supplier_id,p.base_unit_id,p.sku,p.barcode,p.name,p.brand,p.product_kind,p.metadata,p.minimum_stock_milli,p.track_batch,COALESCE(pc.average_cost_per_base_milli,0),CASE WHEN pr.product_id IS NULL THEN 'weighted_average' ELSE 'recipe' END,p.status,p.version,p.created_at,p.updated_at FROM products p LEFT JOIN product_costs pc ON pc.product_id=p.id LEFT JOIN product_recipes pr ON pr.product_id=p.id WHERE p.id=$1 AND p.store_id=$2`, id, storeID).Scan(&v.ID, &v.CategoryID, &v.PrimarySupplierID, &v.BaseUnitID, &v.SKU, &v.Barcode, &v.Name, &v.Brand, &v.ProductKind, &v.Metadata, &v.MinimumStockMilli, &v.TrackBatch, &v.HPPPerBaseMilli, &v.HPPMethod, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt)
	return v, err
}
func (r *Repository) ListProducts(ctx context.Context, storeID, query, status string, limit, offset int) ([]Product, error) {
	rows, err := r.db.Query(ctx, `SELECT p.id,p.category_id,p.primary_supplier_id,p.base_unit_id,p.sku,p.barcode,p.name,p.brand,p.product_kind,p.metadata,p.minimum_stock_milli,p.track_batch,COALESCE(pc.average_cost_per_base_milli,0),CASE WHEN pr.product_id IS NULL THEN 'weighted_average' ELSE 'recipe' END,p.status,p.version,p.created_at,p.updated_at FROM products p LEFT JOIN product_costs pc ON pc.product_id=p.id LEFT JOIN product_recipes pr ON pr.product_id=p.id WHERE p.store_id=$1 AND ($2='' OR p.name ILIKE '%'||$2||'%' OR p.sku ILIKE '%'||$2||'%' OR p.barcode=$2) AND ($3='' OR p.status=$3) ORDER BY p.name LIMIT $4 OFFSET $5`, storeID, query, status, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Product{}
	for rows.Next() {
		var v Product
		if err = rows.Scan(&v.ID, &v.CategoryID, &v.PrimarySupplierID, &v.BaseUnitID, &v.SKU, &v.Barcode, &v.Name, &v.Brand, &v.ProductKind, &v.Metadata, &v.MinimumStockMilli, &v.TrackBatch, &v.HPPPerBaseMilli, &v.HPPMethod, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *Repository) UpdateProduct(ctx context.Context, storeID, id string, in ProductInput, status string, version int64) (Product, error) {
	var v Product
	metadata, _ := json.Marshal(in.Metadata)
	err := r.db.QueryRow(ctx, `UPDATE products SET category_id=$3,primary_supplier_id=$4,base_unit_id=$5,sku=$6,barcode=NULLIF($7,''),name=$8,brand=$9,product_kind=$10,metadata=$11,minimum_stock_milli=$12,track_batch=$13,status=$14 WHERE id=$1 AND store_id=$2 AND version=$15 RETURNING id,category_id,primary_supplier_id,base_unit_id,sku,barcode,name,brand,product_kind,metadata,minimum_stock_milli,track_batch,status,version,created_at,updated_at`, id, storeID, in.CategoryID, in.PrimarySupplierID, in.BaseUnitID, in.SKU, stringValue(in.Barcode), in.Name, in.Brand, in.ProductKind, string(metadata), in.MinimumStockMilli, in.TrackBatch, status, version).Scan(&v.ID, &v.CategoryID, &v.PrimarySupplierID, &v.BaseUnitID, &v.SKU, &v.Barcode, &v.Name, &v.Brand, &v.ProductKind, &v.Metadata, &v.MinimumStockMilli, &v.TrackBatch, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt)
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
		UNION ALL SELECT 1 FROM product_recipe_items WHERE ingredient_product_id=$1
	)`, id).Scan(&used)
	if err != nil {
		return err
	}
	if used {
		return ErrProductInUse
	}
	if _, err = tx.Exec(ctx, `DELETE FROM product_recipes WHERE product_id=$1`, id); err != nil {
		return err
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

func (r *Repository) GetRecipe(ctx context.Context, storeID, productID string) (Recipe, error) {
	var value Recipe
	err := r.db.QueryRow(ctx, `SELECT pr.product_id,pr.yield_quantity_milli,COALESCE(pc.average_cost_per_base_milli,0),pr.version FROM product_recipes pr JOIN products p ON p.id=pr.product_id LEFT JOIN product_costs pc ON pc.product_id=pr.product_id WHERE pr.product_id=$1 AND p.store_id=$2`, productID, storeID).Scan(&value.ProductID, &value.YieldQuantityMilli, &value.HPPPerBaseMilli, &value.Version)
	if err != nil {
		return value, err
	}
	rows, err := r.db.Query(ctx, `SELECT ri.id,ri.ingredient_product_id,p.name,ri.quantity_milli,COALESCE(pc.average_cost_per_base_milli,0),ri.quantity_milli*COALESCE(pc.average_cost_per_base_milli,0)/1000 FROM product_recipe_items ri JOIN products p ON p.id=ri.ingredient_product_id LEFT JOIN product_costs pc ON pc.product_id=p.id WHERE ri.recipe_product_id=$1 ORDER BY p.name`, productID)
	if err != nil {
		return value, err
	}
	defer rows.Close()
	value.Items = []RecipeItem{}
	for rows.Next() {
		var item RecipeItem
		if err = rows.Scan(&item.ID, &item.IngredientProductID, &item.IngredientName, &item.QuantityMilli, &item.HPPPerBaseMilli, &item.CostTotal); err != nil {
			return value, err
		}
		value.Items = append(value.Items, item)
	}
	return value, rows.Err()
}

func (r *Repository) SaveRecipe(ctx context.Context, storeID, productID string, in RecipeInput) (Recipe, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Recipe{}, err
	}
	defer tx.Rollback(ctx)
	var kind string
	if err = tx.QueryRow(ctx, `SELECT product_kind FROM products WHERE id=$1 AND store_id=$2 FOR UPDATE`, productID, storeID).Scan(&kind); err != nil {
		return Recipe{}, err
	}
	if kind != "menu" {
		return Recipe{}, errors.New("recipe is only available for menu products")
	}
	if _, err = tx.Exec(ctx, `INSERT INTO product_recipes(product_id,yield_quantity_milli) VALUES($1,$2) ON CONFLICT(product_id) DO UPDATE SET yield_quantity_milli=EXCLUDED.yield_quantity_milli`, productID, in.YieldQuantityMilli); err != nil {
		return Recipe{}, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM product_recipe_items WHERE recipe_product_id=$1`, productID); err != nil {
		return Recipe{}, err
	}
	for _, item := range in.Items {
		tag, execErr := tx.Exec(ctx, `INSERT INTO product_recipe_items(recipe_product_id,ingredient_product_id,quantity_milli) SELECT $1,p.id,$3 FROM products p WHERE p.id=$2 AND p.store_id=$4 AND p.status='active' AND p.product_kind<>'menu'`, productID, item.IngredientProductID, item.QuantityMilli, storeID)
		if execErr != nil || tag.RowsAffected() != 1 {
			if execErr != nil {
				return Recipe{}, execErr
			}
			return Recipe{}, pgx.ErrNoRows
		}
	}
	var hpp int64
	if err = tx.QueryRow(ctx, `SELECT COALESCE(sum(ri.quantity_milli*COALESCE(pc.average_cost_per_base_milli,0)/1000),0)*1000/pr.yield_quantity_milli FROM product_recipes pr JOIN product_recipe_items ri ON ri.recipe_product_id=pr.product_id LEFT JOIN product_costs pc ON pc.product_id=ri.ingredient_product_id WHERE pr.product_id=$1 GROUP BY pr.yield_quantity_milli`, productID).Scan(&hpp); err != nil {
		return Recipe{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO product_costs(product_id,last_cost_per_base_milli,average_cost_per_base_milli) VALUES($1,$2,$2) ON CONFLICT(product_id) DO UPDATE SET last_cost_per_base_milli=$2,average_cost_per_base_milli=$2,updated_at=now()`, productID, hpp); err != nil {
		return Recipe{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Recipe{}, err
	}
	return r.GetRecipe(ctx, storeID, productID)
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
