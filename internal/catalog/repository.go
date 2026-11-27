package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/pos/backend/internal/platform/database"
	"github.com/pos/backend/internal/purchase"
	"math"
	"math/big"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct{ db *pgxpool.Pool }

var ErrProductInUse = errors.New("product has transaction history")
var ErrCategoryInUse = errors.New("category is used by products")
var ErrUnitInUse = errors.New("unit is used by products")
var ErrProductExists = errors.New("product sku or barcode already exists")
var ErrProductUnitExists = errors.New("unit already added to product")
var ErrInvalidReference = errors.New("product reference does not belong to store")
var ErrInvalidRecipe = errors.New("invalid product recipe")
var ErrProtectedProductField = errors.New("protected product fields cannot be changed after history exists")
var ErrProductUnitCommercialHistory = errors.New("product unit conversion is locked by commercial history")
var ErrProductUnitStockCorrection = errors.New("product unit stock correction cannot be applied safely")

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

func normalizeBarcode(value *string) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(*value)
}

func barcodeExistsForProductTx(ctx context.Context, tx pgx.Tx, storeID, barcode, productID string) (bool, error) {
	if strings.TrimSpace(barcode) == "" {
		return false, nil
	}
	var exists bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1
		FROM products
		WHERE store_id=$1 AND barcode=$2 AND ($3='' OR id::text<>$3)
		UNION ALL
		SELECT 1
		FROM product_units
		WHERE store_id=$1 AND barcode=$2 AND ($3='' OR product_id::text<>$3)
	)`, storeID, barcode, productID).Scan(&exists)
	return exists, err
}

func barcodeExistsForProductUnitTx(ctx context.Context, tx pgx.Tx, storeID, barcode, productID, productUnitID string) (bool, error) {
	if strings.TrimSpace(barcode) == "" {
		return false, nil
	}
	var exists bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1
		FROM products
		WHERE store_id=$1 AND barcode=$2 AND ($3='' OR id::text<>$3)
		UNION ALL
		SELECT 1
		FROM product_units
		WHERE store_id=$1 AND barcode=$2 AND ($4='' OR id::text<>$4)
	)`, storeID, barcode, productID, productUnitID).Scan(&exists)
	return exists, err
}

func productHasHistoryTx(ctx context.Context, tx pgx.Tx, productID string) (bool, error) {
	var exists bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM sale_items WHERE product_id=$1
		UNION ALL SELECT 1 FROM purchase_items WHERE product_id=$1
		UNION ALL SELECT 1 FROM stock_movements WHERE product_id=$1
		UNION ALL SELECT 1 FROM return_items WHERE product_id=$1
		UNION ALL SELECT 1 FROM product_recipe_items WHERE ingredient_product_id=$1 OR recipe_product_id=$1
	)`, productID).Scan(&exists)
	return exists, err
}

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
	return v, database.VersionError(ctx, r.db, err, `SELECT EXISTS(SELECT 1 FROM categories WHERE id=$1 AND store_id=$2)`, id, storeID)
}
func (r *Repository) DeleteCategory(ctx context.Context, storeID, id string) error {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var lockedID string
	if err = tx.QueryRow(ctx, `SELECT id FROM categories WHERE id=$1 AND store_id=$2 FOR UPDATE`, id, storeID).Scan(&lockedID); err != nil {
		return err
	}
	var used bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM products WHERE category_id=$1)`, id).Scan(&used); err != nil {
		return err
	}
	if used {
		return ErrCategoryInUse
	}
	if _, err = tx.Exec(ctx, `DELETE FROM categories WHERE id=$1 AND store_id=$2`, id, storeID); err != nil {
		return err
	}
	return tx.Commit(ctx)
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
	err := r.db.QueryRow(ctx, `INSERT INTO units(store_id,code,name,allows_fraction) VALUES($1,upper(btrim($2)),btrim($3),$4) RETURNING id,code,name,allows_fraction`, storeID, code, name, fraction).Scan(&v.ID, &v.Code, &v.Name, &v.AllowsFraction)
	return v, err
}
func (r *Repository) UpdateUnit(ctx context.Context, storeID, id, code, name string, fraction bool) (Unit, error) {
	var v Unit
	err := r.db.QueryRow(ctx, `UPDATE units SET code=upper($3),name=$4,allows_fraction=$5 WHERE id=$1 AND store_id=$2 RETURNING id,code,name,allows_fraction`, id, storeID, strings.TrimSpace(code), strings.TrimSpace(name), fraction).Scan(&v.ID, &v.Code, &v.Name, &v.AllowsFraction)
	return v, err
}
func (r *Repository) DeleteUnit(ctx context.Context, storeID, id string) error {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var lockedID string
	if err = tx.QueryRow(ctx, `SELECT id FROM units WHERE id=$1 AND store_id=$2 FOR UPDATE`, id, storeID).Scan(&lockedID); err != nil {
		return err
	}
	var used bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM products WHERE base_unit_id=$1 UNION ALL SELECT 1 FROM product_units WHERE unit_id=$1)`, id).Scan(&used); err != nil {
		return err
	}
	if used {
		return ErrUnitInUse
	}
	if _, err = tx.Exec(ctx, `DELETE FROM units WHERE id=$1 AND store_id=$2`, id, storeID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *Repository) CreateProduct(ctx context.Context, storeID string, in ProductInput) (Product, error) {
	return r.CreateProductBundle(ctx, storeID, CreateProductInput{ProductInput: in})
}

func createProductInitialCostPerBase(purchasePrice, conversionFactorMilli int64) (int64, error) {
	if purchasePrice < 0 || conversionFactorMilli <= 0 {
		return 0, ErrInvalidProduct
	}
	value := new(big.Int).Mul(big.NewInt(purchasePrice), big.NewInt(1000))
	value.Quo(value, big.NewInt(conversionFactorMilli))
	if !value.IsInt64() || value.Sign() < 0 {
		return 0, ErrInvalidProduct
	}
	return value.Int64(), nil
}

func (r *Repository) CreateProductBundle(ctx context.Context, storeID string, input CreateProductInput) (Product, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Product{}, err
	}
	defer tx.Rollback(ctx)

	in := input.ProductInput
	productUnits := createProductUnits(input)
	var referencesValid bool
	err = tx.QueryRow(ctx, `SELECT
		EXISTS(SELECT 1 FROM units WHERE id=$2 AND store_id=$1)
		AND ($3::uuid IS NULL OR EXISTS(SELECT 1 FROM categories WHERE id=$3 AND store_id=$1))
		AND ($4::uuid IS NULL OR EXISTS(SELECT 1 FROM suppliers WHERE id=$4 AND store_id=$1))`,
		storeID, in.BaseUnitID, in.CategoryID, in.PrimarySupplierID).Scan(&referencesValid)
	if err != nil {
		return Product{}, err
	}
	if !referencesValid {
		return Product{}, ErrInvalidReference
	}

	productBarcode := normalizeBarcode(in.Barcode)
	if exists, existsErr := barcodeExistsForProductTx(ctx, tx, storeID, productBarcode, ""); existsErr != nil {
		return Product{}, existsErr
	} else if exists {
		return Product{}, ErrProductExists
	}
	seenBarcodes := map[string]struct{}{}
	for _, unit := range productUnits {
		unitBarcode := normalizeBarcode(unit.Barcode)
		if unitBarcode == "" && unit.UnitID == in.BaseUnitID {
			unitBarcode = productBarcode
		}
		barcodeKey := strings.ToLower(unitBarcode)
		if barcodeKey != "" {
			if _, exists := seenBarcodes[barcodeKey]; exists {
				return Product{}, ErrProductExists
			}
			seenBarcodes[barcodeKey] = struct{}{}
		}
		if unitBarcode != "" && unitBarcode != productBarcode {
			if exists, existsErr := barcodeExistsForProductUnitTx(ctx, tx, storeID, unitBarcode, "", ""); existsErr != nil {
				return Product{}, existsErr
			} else if exists {
				return Product{}, ErrProductExists
			}
		}
	}

	metadata, err := json.Marshal(in.Metadata)
	if err != nil {
		return Product{}, ErrInvalidProduct
	}
	var productID string
	err = tx.QueryRow(ctx, `INSERT INTO products(store_id,category_id,primary_supplier_id,base_unit_id,sku,barcode,name,brand,product_kind,metadata,minimum_stock_milli,track_batch)
		VALUES($1,$2,$3,$4,$5,NULLIF($6,''),$7,$8,$9,$10,$11,$12) RETURNING id`,
		storeID, in.CategoryID, in.PrimarySupplierID, in.BaseUnitID, in.SKU, stringValue(in.Barcode),
		in.Name, in.Brand, in.ProductKind, string(metadata), in.MinimumStockMilli, in.TrackBatch).Scan(&productID)
	if productUniqueViolation(err) {
		return Product{}, ErrProductExists
	}
	if err != nil {
		return Product{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO product_costs(product_id) VALUES($1)`, productID); err != nil {
		return Product{}, err
	}

	var initialCostPerBase int64
	var initialCostConversion int64
	for _, unit := range productUnits {
		unitBarcode := unit.Barcode
		if normalizeBarcode(unitBarcode) == "" && unit.UnitID == in.BaseUnitID {
			unitBarcode = in.Barcode
		}
		tag, execErr := tx.Exec(ctx, `INSERT INTO product_units(store_id,product_id,unit_id,barcode,conversion_factor_milli,sale_price,sale_price_general,sale_price_reseller,sale_price_agent,purchase_price,is_default_sale)
			SELECT $2,$1,u.id,NULLIF($11,''),$4,$5,$6,$7,$8,$9,$10 FROM units u WHERE u.id=$3 AND u.store_id=$2`,
			productID, storeID, unit.UnitID, unit.ConversionFactorMilli, unit.SalePrice, unit.SalePriceGeneral, unit.SalePriceReseller, unit.SalePriceAgent, unit.PurchasePrice, unit.IsDefaultSale, stringValue(unitBarcode))
		if execErr != nil {
			if productUniqueViolation(execErr) {
				return Product{}, ErrProductExists
			}
			return Product{}, execErr
		}
		if tag.RowsAffected() != 1 {
			return Product{}, ErrInvalidReference
		}
		if in.ProductKind != "menu" && in.ProductKind != "service" && unit.PurchasePrice > 0 && unit.ConversionFactorMilli >= initialCostConversion {
			computedCost, costErr := createProductInitialCostPerBase(unit.PurchasePrice, unit.ConversionFactorMilli)
			if costErr != nil {
				return Product{}, costErr
			}
			initialCostPerBase = computedCost
			initialCostConversion = unit.ConversionFactorMilli
		}
	}
	if initialCostPerBase > 0 {
		if _, err = tx.Exec(ctx, `UPDATE product_costs SET last_cost_per_base_milli=$2,average_cost_per_base_milli=$2,updated_at=now() WHERE product_id=$1`,
			productID, initialCostPerBase); err != nil {
			return Product{}, err
		}
	}

	if input.Recipe != nil {
		if err = r.createRecipe(ctx, tx, storeID, productID, *input.Recipe); err != nil {
			return Product{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return Product{}, err
	}
	return r.GetProduct(ctx, storeID, productID)
}

func (r *Repository) createRecipe(ctx context.Context, tx pgx.Tx, storeID, productID string, in RecipeInput) error {
	if _, err := tx.Exec(ctx, `INSERT INTO product_recipes(product_id,yield_quantity_milli) VALUES($1,$2)`, productID, in.YieldQuantityMilli); err != nil {
		return err
	}

	totalCostNumerator := new(big.Int)
	for _, item := range in.Items {
		var ingredientCost int64
		err := tx.QueryRow(ctx, `SELECT COALESCE(NULLIF(pc.average_cost_per_base_milli,0),pc.last_cost_per_base_milli,0)
			FROM products p LEFT JOIN product_costs pc ON pc.product_id=p.id
			WHERE p.id=$1 AND p.store_id=$2 AND p.status='active' AND p.product_kind NOT IN ('menu','service')`,
			item.IngredientProductID, storeID).Scan(&ingredientCost)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidRecipe
		}
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO product_recipe_items(recipe_product_id,ingredient_product_id,quantity_milli) VALUES($1,$2,$3)`,
			productID, item.IngredientProductID, item.QuantityMilli); err != nil {
			if productUniqueViolation(err) {
				return ErrInvalidRecipe
			}
			return err
		}
		line := new(big.Int).Mul(big.NewInt(item.QuantityMilli), big.NewInt(ingredientCost))
		totalCostNumerator.Add(totalCostNumerator, line)
	}
	hpp, err := calculateRecipeHPP(totalCostNumerator, in.YieldQuantityMilli)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE product_costs SET last_cost_per_base_milli=$2,average_cost_per_base_milli=$2,updated_at=now() WHERE product_id=$1`, productID, hpp)
	return err
}
func (r *Repository) GetProduct(ctx context.Context, storeID, id string) (Product, error) {
	var v Product
	err := r.db.QueryRow(ctx, `SELECT p.id,p.category_id,p.primary_supplier_id,p.base_unit_id,p.sku,p.barcode,p.name,p.brand,p.product_kind,p.metadata,p.minimum_stock_milli,p.track_batch,COALESCE(pc.average_cost_per_base_milli,0),CASE WHEN pr.product_id IS NULL THEN 'weighted_average' ELSE 'recipe' END,p.status,p.version,p.created_at,p.updated_at,CASE WHEN p.image_key='' THEN '' ELSE '/api/v1/products/'||p.id||'/image?v='||md5(p.image_key) END FROM products p LEFT JOIN product_costs pc ON pc.product_id=p.id LEFT JOIN product_recipes pr ON pr.product_id=p.id WHERE p.id=$1 AND p.store_id=$2`, id, storeID).Scan(&v.ID, &v.CategoryID, &v.PrimarySupplierID, &v.BaseUnitID, &v.SKU, &v.Barcode, &v.Name, &v.Brand, &v.ProductKind, &v.Metadata, &v.MinimumStockMilli, &v.TrackBatch, &v.HPPPerBaseMilli, &v.HPPMethod, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt, &v.ImageURL)
	return v, err
}
func (r *Repository) ListProducts(ctx context.Context, storeID, query, status string, limit, offset int) ([]Product, error) {
	rows, err := r.db.Query(ctx, `SELECT p.id,p.category_id,p.primary_supplier_id,p.base_unit_id,p.sku,p.barcode,p.name,p.brand,p.product_kind,p.metadata,p.minimum_stock_milli,p.track_batch,COALESCE(pc.average_cost_per_base_milli,0),CASE WHEN pr.product_id IS NULL THEN 'weighted_average' ELSE 'recipe' END,p.status,p.version,p.created_at,p.updated_at,CASE WHEN p.image_key='' THEN '' ELSE '/api/v1/products/'||p.id||'/image?v='||md5(p.image_key) END FROM products p LEFT JOIN product_costs pc ON pc.product_id=p.id LEFT JOIN product_recipes pr ON pr.product_id=p.id WHERE p.store_id=$1 AND ($2='' OR p.name ILIKE '%'||$2||'%' OR p.sku ILIKE '%'||$2||'%' OR p.barcode=$2 OR EXISTS(SELECT 1 FROM product_units pu WHERE pu.product_id=p.id AND pu.store_id=$1 AND pu.barcode=$2)) AND ($3='' OR p.status=$3) ORDER BY p.name,p.id LIMIT $4 OFFSET $5`, storeID, query, status, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Product{}
	for rows.Next() {
		var v Product
		if err = rows.Scan(&v.ID, &v.CategoryID, &v.PrimarySupplierID, &v.BaseUnitID, &v.SKU, &v.Barcode, &v.Name, &v.Brand, &v.ProductKind, &v.Metadata, &v.MinimumStockMilli, &v.TrackBatch, &v.HPPPerBaseMilli, &v.HPPMethod, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt, &v.ImageURL); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *Repository) UpdateProduct(ctx context.Context, storeID, id string, in ProductInput, status string, version int64) (Product, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Product{}, err
	}
	defer tx.Rollback(ctx)

	var current Product
	err = tx.QueryRow(ctx, `SELECT id,category_id,primary_supplier_id,base_unit_id,sku,barcode,name,brand,product_kind,metadata,minimum_stock_milli,track_batch,status,version,created_at,updated_at FROM products WHERE id=$1 AND store_id=$2 FOR UPDATE`, id, storeID).Scan(&current.ID, &current.CategoryID, &current.PrimarySupplierID, &current.BaseUnitID, &current.SKU, &current.Barcode, &current.Name, &current.Brand, &current.ProductKind, &current.Metadata, &current.MinimumStockMilli, &current.TrackBatch, &current.Status, &current.Version, &current.CreatedAt, &current.UpdatedAt)
	if err != nil {
		return Product{}, err
	}
	if current.Version != version {
		return Product{}, database.ErrVersionConflict
	}

	var referencesValid bool
	err = tx.QueryRow(ctx, `SELECT
		EXISTS(SELECT 1 FROM units WHERE id=$2 AND store_id=$1)
		AND ($3::uuid IS NULL OR EXISTS(SELECT 1 FROM categories WHERE id=$3 AND store_id=$1))
		AND ($4::uuid IS NULL OR EXISTS(SELECT 1 FROM suppliers WHERE id=$4 AND store_id=$1))`,
		storeID, in.BaseUnitID, in.CategoryID, in.PrimarySupplierID).Scan(&referencesValid)
	if err != nil {
		return Product{}, err
	}
	if !referencesValid {
		return Product{}, ErrInvalidReference
	}

	hasHistory, err := productHasHistoryTx(ctx, tx, id)
	if err != nil {
		return Product{}, err
	}
	if hasHistory && (current.BaseUnitID != in.BaseUnitID || current.ProductKind != in.ProductKind || current.TrackBatch != in.TrackBatch) {
		return Product{}, ErrProtectedProductField
	}

	if current.BaseUnitID != in.BaseUnitID {
		// Faktor konversi relatif terhadap satuan dasar: hanya produk dengan
		// satu baris satuan (milik satuan dasar lama) yang aman diganti.
		var units, others int64
		if err = tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE unit_id<>$2) FROM product_units WHERE product_id=$1`, id, current.BaseUnitID).Scan(&units, &others); err != nil {
			return Product{}, err
		}
		if units > 1 || others > 0 {
			return Product{}, ErrBaseUnitInUse
		}
		if _, err = tx.Exec(ctx, `UPDATE product_units SET unit_id=$2 WHERE product_id=$1`, id, in.BaseUnitID); err != nil {
			return Product{}, err
		}
	}

	barcode := normalizeBarcode(in.Barcode)
	if exists, existsErr := barcodeExistsForProductTx(ctx, tx, storeID, barcode, id); existsErr != nil {
		return Product{}, existsErr
	} else if exists {
		return Product{}, ErrProductExists
	}

	metadata, _ := json.Marshal(in.Metadata)
	var v Product
	err = tx.QueryRow(ctx, `UPDATE products SET category_id=$3,primary_supplier_id=$4,base_unit_id=$5,sku=$6,barcode=NULLIF($7,''),name=$8,brand=$9,product_kind=$10,metadata=$11,minimum_stock_milli=$12,track_batch=$13,status=$14 WHERE id=$1 AND store_id=$2 AND version=$15 RETURNING id,category_id,primary_supplier_id,base_unit_id,sku,barcode,name,brand,product_kind,metadata,minimum_stock_milli,track_batch,status,version,created_at,updated_at`, id, storeID, in.CategoryID, in.PrimarySupplierID, in.BaseUnitID, in.SKU, barcode, in.Name, in.Brand, in.ProductKind, string(metadata), in.MinimumStockMilli, in.TrackBatch, status, version).Scan(&v.ID, &v.CategoryID, &v.PrimarySupplierID, &v.BaseUnitID, &v.SKU, &v.Barcode, &v.Name, &v.Brand, &v.ProductKind, &v.Metadata, &v.MinimumStockMilli, &v.TrackBatch, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt)
	if productUniqueViolation(err) {
		return Product{}, ErrProductExists
	}
	if err != nil {
		return Product{}, err
	}
	// Barcode satuan dasar mengikuti barcode produk bila keduanya sebelumnya sama.
	if _, err = tx.Exec(ctx, `UPDATE product_units SET barcode=$4 WHERE product_id=$1 AND unit_id=$2 AND barcode IS NOT DISTINCT FROM $3 AND barcode IS DISTINCT FROM $4`, id, v.BaseUnitID, current.Barcode, v.Barcode); err != nil {
		if productUniqueViolation(err) {
			return Product{}, ErrProductExists
		}
		return Product{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Product{}, err
	}
	return r.GetProduct(ctx, storeID, v.ID)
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
	err := r.db.QueryRow(ctx, `SELECT pr.product_id,pr.yield_quantity_milli,COALESCE(NULLIF(pc.average_cost_per_base_milli,0),pc.last_cost_per_base_milli,0),pr.version FROM product_recipes pr JOIN products p ON p.id=pr.product_id LEFT JOIN product_costs pc ON pc.product_id=pr.product_id WHERE pr.product_id=$1 AND p.store_id=$2`, productID, storeID).Scan(&value.ProductID, &value.YieldQuantityMilli, &value.HPPPerBaseMilli, &value.Version)
	if err != nil {
		return value, err
	}
	rows, err := r.db.Query(ctx, `SELECT ri.id,ri.ingredient_product_id,p.name,ri.quantity_milli,COALESCE(NULLIF(pc.average_cost_per_base_milli,0),pc.last_cost_per_base_milli,0),ri.quantity_milli*COALESCE(NULLIF(pc.average_cost_per_base_milli,0),pc.last_cost_per_base_milli,0)/1000 FROM product_recipe_items ri JOIN products p ON p.id=ri.ingredient_product_id LEFT JOIN product_costs pc ON pc.product_id=p.id WHERE ri.recipe_product_id=$1 ORDER BY p.name`, productID)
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
		return Recipe{}, ErrInvalidRecipe
	}
	if in.Version > 0 {
		var current int64
		err = tx.QueryRow(ctx, `SELECT version FROM product_recipes WHERE product_id=$1`, productID).Scan(&current)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Recipe{}, err
		}
		if current != in.Version {
			return Recipe{}, database.ErrVersionConflict
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO product_recipes(product_id,yield_quantity_milli) VALUES($1,$2) ON CONFLICT(product_id) DO UPDATE SET yield_quantity_milli=EXCLUDED.yield_quantity_milli`, productID, in.YieldQuantityMilli); err != nil {
		return Recipe{}, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM product_recipe_items WHERE recipe_product_id=$1`, productID); err != nil {
		return Recipe{}, err
	}
	totalCostNumerator := new(big.Int)
	for _, item := range in.Items {
		var ingredientCost int64
		err = tx.QueryRow(ctx, `SELECT COALESCE(NULLIF(pc.average_cost_per_base_milli,0),pc.last_cost_per_base_milli,0)
			FROM products p LEFT JOIN product_costs pc ON pc.product_id=p.id
			WHERE p.id=$1 AND p.store_id=$2 AND p.status='active' AND p.product_kind NOT IN ('menu','service')`,
			item.IngredientProductID, storeID).Scan(&ingredientCost)
		if errors.Is(err, pgx.ErrNoRows) {
			return Recipe{}, ErrInvalidRecipe
		}
		if err != nil {
			return Recipe{}, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO product_recipe_items(recipe_product_id,ingredient_product_id,quantity_milli) VALUES($1,$2,$3)`,
			productID, item.IngredientProductID, item.QuantityMilli)
		if productUniqueViolation(err) {
			return Recipe{}, ErrInvalidRecipe
		}
		if err != nil {
			return Recipe{}, err
		}
		line := new(big.Int).Mul(big.NewInt(item.QuantityMilli), big.NewInt(ingredientCost))
		totalCostNumerator.Add(totalCostNumerator, line)
	}
	hpp, calculationErr := calculateRecipeHPP(totalCostNumerator, in.YieldQuantityMilli)
	if calculationErr != nil {
		return Recipe{}, calculationErr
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
	normalizeProductUnitPrices(&in)
	if in.ConversionFactorMilli != 1000 {
		var isBase bool
		if err := r.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM products WHERE id=$1 AND store_id=$2 AND base_unit_id=$3)`, productID, storeID, in.UnitID).Scan(&isBase); err != nil {
			return ProductUnit{}, err
		}
		if isBase {
			return ProductUnit{}, ErrInvalidProduct
		}
	}
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return ProductUnit{}, err
	}
	defer tx.Rollback(ctx)
	barcode := normalizeBarcode(in.Barcode)
	if exists, existsErr := barcodeExistsForProductUnitTx(ctx, tx, storeID, barcode, productID, ""); existsErr != nil {
		return ProductUnit{}, existsErr
	} else if exists {
		return ProductUnit{}, ErrProductExists
	}
	var v ProductUnit
	err = tx.QueryRow(ctx, `INSERT INTO product_units(store_id,product_id,unit_id,barcode,conversion_factor_milli,sale_price,sale_price_general,sale_price_reseller,sale_price_agent,purchase_price,is_default_sale)
		SELECT p.store_id,p.id,u.id,NULLIF($11,''),$4,$5,$6,$7,$8,$9,$10 FROM products p JOIN units u ON u.id=$3 AND u.store_id=p.store_id
		WHERE p.id=$1 AND p.store_id=$2 RETURNING id,product_id,unit_id,barcode,conversion_factor_milli,sale_price,sale_price_general,sale_price_reseller,sale_price_agent,purchase_price,is_default_sale,version`,
		productID, storeID, in.UnitID, in.ConversionFactorMilli, in.SalePrice, in.SalePriceGeneral, in.SalePriceReseller, in.SalePriceAgent, in.PurchasePrice, in.IsDefaultSale, barcode).Scan(&v.ID, &v.ProductID, &v.UnitID, &v.Barcode, &v.ConversionFactorMilli, &v.SalePrice, &v.SalePriceGeneral, &v.SalePriceReseller, &v.SalePriceAgent, &v.PurchasePrice, &v.IsDefaultSale, &v.Version)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.ConstraintName == "product_units_product_id_unit_id_key" {
			return v, ErrProductUnitExists
		}
		if productUniqueViolation(err) {
			return v, ErrProductExists
		}
		return v, err
	}
	if err = singleDefaultTx(ctx, tx, v.ProductID, v.ID, v.IsDefaultSale); err != nil {
		return ProductUnit{}, err
	}
	if err = tx.QueryRow(ctx, `SELECT code,name FROM units WHERE id=$1 AND store_id=$2`, v.UnitID, storeID).Scan(&v.UnitCode, &v.UnitName); err != nil {
		return ProductUnit{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ProductUnit{}, err
	}
	return v, nil
}

func (r *Repository) UpdateProductUnit(ctx context.Context, storeID, userID, deviceID, productUnitID string, in ProductUnitInput, version int64) (v ProductUnit, err error) {
	normalizeProductUnitPrices(&in)
	// Koreksi stok membaca saldo, jadi harus serializable seperti penjualan.
	err = database.RetrySerializable(ctx, func() error {
		var attemptErr error
		v, attemptErr = r.updateProductUnitOnce(ctx, storeID, userID, deviceID, productUnitID, in, version)
		return attemptErr
	})
	return v, err
}

func (r *Repository) updateProductUnitOnce(ctx context.Context, storeID, userID, deviceID, productUnitID string, in ProductUnitInput, version int64) (ProductUnit, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return ProductUnit{}, err
	}
	defer tx.Rollback(ctx)

	var current ProductUnit
	var baseUnitID string
	err = tx.QueryRow(ctx, `SELECT pu.id,pu.product_id,pu.unit_id,pu.barcode,pu.conversion_factor_milli,pu.version,p.base_unit_id
		FROM product_units pu
		JOIN products p ON p.id=pu.product_id
		WHERE pu.id=$1 AND p.store_id=$2
		FOR UPDATE`, productUnitID, storeID).Scan(
		&current.ID,
		&current.ProductID,
		&current.UnitID,
		&current.Barcode,
		&current.ConversionFactorMilli,
		&current.Version,
		&baseUnitID,
	)
	if err != nil {
		return ProductUnit{}, err
	}
	if current.Version != version {
		return ProductUnit{}, database.ErrVersionConflict
	}

	var referencesValid bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM units WHERE id=$1 AND store_id=$2)`, in.UnitID, storeID).Scan(&referencesValid); err != nil {
		return ProductUnit{}, err
	}
	if !referencesValid {
		return ProductUnit{}, ErrInvalidReference
	}

	isBaseUnit := current.UnitID == baseUnitID
	if isBaseUnit && (in.UnitID != current.UnitID || in.ConversionFactorMilli != 1000) || !isBaseUnit && in.UnitID == baseUnitID && in.ConversionFactorMilli != 1000 {
		return ProductUnit{}, ErrProtectedProductField
	}

	unitChanged := current.UnitID != in.UnitID
	conversionChanged := current.ConversionFactorMilli != in.ConversionFactorMilli
	if unitChanged {
		var used bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM sale_items WHERE product_unit_id=$1
			UNION ALL SELECT 1 FROM purchase_items WHERE product_unit_id=$1
			UNION ALL SELECT 1 FROM stock_movements WHERE product_unit_id=$1
		)`, productUnitID).Scan(&used); err != nil {
			return ProductUnit{}, err
		}
		if used {
			return ProductUnit{}, ErrProtectedProductField
		}
	}

	var stockCorrection int64
	var correctedBalance int64
	if conversionChanged {
		var commercialHistory bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT 1 FROM sale_items WHERE product_unit_id=$1
			UNION ALL SELECT 1 FROM purchase_items WHERE product_unit_id=$1
		)`, productUnitID).Scan(&commercialHistory); err != nil {
			return ProductUnit{}, err
		}
		if commercialHistory {
			return ProductUnit{}, ErrProductUnitCommercialHistory
		}

		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, current.ProductID); err != nil {
			return ProductUnit{}, err
		}

		var hasBatchMovement bool
		err = tx.QueryRow(ctx, `WITH latest_opname AS (
			SELECT seq
			FROM stock_movements
			WHERE product_id=$1 AND movement_type='opname'
			ORDER BY seq DESC
			LIMIT 1
		), affected AS (
			SELECT sm.unit_quantity_milli,sm.batch_id
			FROM stock_movements sm
			WHERE sm.product_unit_id=$2
			  AND sm.reference_type='manual'
			  AND sm.unit_quantity_milli IS NOT NULL
			  AND sm.seq > COALESCE((SELECT seq FROM latest_opname),0)
			  -- Opname tanpa selisih tidak membuat mutasi, tetapi tetap hasil fisik.
			  AND sm.created_at > COALESCE((SELECT max(i.counted_at) FROM stock_opname_items i JOIN stock_opnames o ON o.id=i.opname_id WHERE i.product_id=$1 AND o.status='confirmed'),'-infinity'::timestamptz)
		)
		SELECT
			EXISTS(SELECT 1 FROM affected WHERE batch_id IS NOT NULL),
			COALESCE(SUM(
				trunc(unit_quantity_milli::numeric*$3::numeric/1000)
				- trunc(unit_quantity_milli::numeric*$4::numeric/1000)
			),0)::bigint
		FROM affected`, current.ProductID, productUnitID, in.ConversionFactorMilli, current.ConversionFactorMilli).Scan(&hasBatchMovement, &stockCorrection)
		if err != nil {
			return ProductUnit{}, err
		}
		if stockCorrection != 0 && hasBatchMovement {
			return ProductUnit{}, ErrProductUnitStockCorrection
		}

		if stockCorrection != 0 {
			var currentBalance int64
			var allowNegative bool
			if err = tx.QueryRow(ctx, `SELECT
				COALESCE((SELECT balance_after_milli FROM stock_movements WHERE product_id=p.id ORDER BY seq DESC LIMIT 1),0)::bigint,
				s.allow_negative_stock
			FROM products p
			JOIN stores s ON s.id=p.store_id
			WHERE p.id=$1 AND p.store_id=$2`, current.ProductID, storeID).Scan(&currentBalance, &allowNegative); err != nil {
				return ProductUnit{}, err
			}
			if (stockCorrection > 0 && currentBalance > math.MaxInt64-stockCorrection) ||
				(stockCorrection < 0 && currentBalance < math.MinInt64-stockCorrection) {
				return ProductUnit{}, ErrProductUnitStockCorrection
			}
			correctedBalance = currentBalance + stockCorrection
			if correctedBalance < 0 && !allowNegative {
				return ProductUnit{}, ErrProductUnitStockCorrection
			}
		}
	}

	barcode := normalizeBarcode(in.Barcode)
	if exists, existsErr := barcodeExistsForProductUnitTx(ctx, tx, storeID, barcode, current.ProductID, productUnitID); existsErr != nil {
		return ProductUnit{}, existsErr
	} else if exists {
		return ProductUnit{}, ErrProductExists
	}

	var v ProductUnit
	err = tx.QueryRow(ctx, `UPDATE product_units
		SET unit_id=$3,barcode=NULLIF($4,''),conversion_factor_milli=$5,sale_price=$6,sale_price_general=$7,sale_price_reseller=$8,sale_price_agent=$9,purchase_price=$10,is_default_sale=$11
		WHERE id=$1 AND store_id=$2 AND version=$12
		RETURNING id,product_id,unit_id,barcode,conversion_factor_milli,sale_price,sale_price_general,sale_price_reseller,sale_price_agent,purchase_price,is_default_sale,version`,
		productUnitID, storeID, in.UnitID, barcode, in.ConversionFactorMilli, in.SalePrice, in.SalePriceGeneral, in.SalePriceReseller, in.SalePriceAgent, in.PurchasePrice, in.IsDefaultSale, version).Scan(
		&v.ID,
		&v.ProductID,
		&v.UnitID,
		&v.Barcode,
		&v.ConversionFactorMilli,
		&v.SalePrice,
		&v.SalePriceGeneral,
		&v.SalePriceReseller,
		&v.SalePriceAgent,
		&v.PurchasePrice,
		&v.IsDefaultSale,
		&v.Version,
	)
	if productUniqueViolation(err) {
		return ProductUnit{}, ErrProductExists
	}
	if err != nil {
		return ProductUnit{}, err
	}

	if stockCorrection != 0 {
		reason := fmt.Sprintf(
			"Koreksi stok otomatis setelah isi satuan diubah dari %s menjadi %s satuan dasar",
			formatConversionFactor(current.ConversionFactorMilli),
			formatConversionFactor(in.ConversionFactorMilli),
		)
		if _, err = tx.Exec(ctx, `INSERT INTO stock_movements(
			id,store_id,product_id,product_unit_id,unit_quantity_milli,batch_id,device_id,movement_type,
			quantity_milli,balance_after_milli,reference_type,reference_id,reason,occurred_at,created_by
		) VALUES($1,$2,$3,$4,NULL,NULL,NULLIF($5,'')::uuid,'adjustment',$6,$7,'unit_conversion',$4,$8,now(),$9)`,
			uuid.NewString(), storeID, current.ProductID, productUnitID, deviceID, stockCorrection, correctedBalance, reason, userID); err != nil {
			return ProductUnit{}, err
		}
	}

	if err = singleDefaultTx(ctx, tx, v.ProductID, v.ID, v.IsDefaultSale); err != nil {
		return ProductUnit{}, err
	}
	if isBaseUnit {
		if _, err = tx.Exec(ctx, `UPDATE products SET barcode=$3 WHERE id=$1 AND barcode IS NOT DISTINCT FROM $2 AND barcode IS DISTINCT FROM $3`, current.ProductID, current.Barcode, v.Barcode); err != nil {
			if productUniqueViolation(err) {
				return ProductUnit{}, ErrProductExists
			}
			return ProductUnit{}, err
		}
	}
	// Belum pernah ada pembelian: HPP awal berasal dari faktor yang salah.
	if conversionChanged && v.PurchasePrice > 0 {
		var bought bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM purchase_items WHERE product_id=$1)`, current.ProductID).Scan(&bought); err != nil {
			return ProductUnit{}, err
		}
		if !bought {
			cost, costErr := createProductInitialCostPerBase(v.PurchasePrice, v.ConversionFactorMilli)
			if costErr != nil {
				return ProductUnit{}, costErr
			}
			if _, err = tx.Exec(ctx, `UPDATE product_costs SET last_cost_per_base_milli=$2,average_cost_per_base_milli=$2,updated_at=now() WHERE product_id=$1 AND EXISTS(SELECT 1 FROM products WHERE id=$1 AND product_kind NOT IN ('menu','service'))`, current.ProductID, cost); err != nil {
				return ProductUnit{}, err
			}
			if err = purchase.RecomputeDependentMenuCosts(ctx, tx, current.ProductID); err != nil {
				return ProductUnit{}, err
			}
		}
	}

	if err = tx.QueryRow(ctx, `SELECT code,name FROM units WHERE id=$1 AND store_id=$2`, v.UnitID, storeID).Scan(&v.UnitCode, &v.UnitName); err != nil {
		return ProductUnit{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ProductUnit{}, err
	}
	return v, nil
}

func formatConversionFactor(value int64) string {
	whole := value / 1000
	fraction := value % 1000
	if fraction == 0 {
		return fmt.Sprintf("%d", whole)
	}
	if fraction < 0 {
		fraction = -fraction
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%d.%03d", whole, fraction), "0"), ".")
}

func (r *Repository) DeleteProductUnit(ctx context.Context, storeID, productUnitID string) error {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var isBase bool
	if err = tx.QueryRow(ctx, `SELECT pu.unit_id=p.base_unit_id FROM product_units pu JOIN products p ON p.id=pu.product_id WHERE pu.id=$1 AND p.store_id=$2 FOR UPDATE`, productUnitID, storeID).Scan(&isBase); err != nil {
		return err
	}
	if isBase {
		return ErrBaseUnitInUse
	}
	var used bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM sale_items WHERE product_unit_id=$1
		UNION ALL SELECT 1 FROM purchase_items WHERE product_unit_id=$1
		UNION ALL SELECT 1 FROM stock_movements WHERE product_unit_id=$1
	)`, productUnitID).Scan(&used); err != nil {
		return err
	}
	if used {
		return ErrProductInUse
	}
	if _, err = tx.Exec(ctx, `DELETE FROM price_rules WHERE product_unit_id=$1`, productUnitID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM product_units WHERE id=$1 AND store_id=$2`, productUnitID, storeID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (r *Repository) ListProductUnits(ctx context.Context, storeID, productID string) ([]ProductUnit, error) {
	rows, err := r.db.Query(ctx, `SELECT pu.id,pu.product_id,pu.unit_id,u.code,u.name,pu.barcode,pu.conversion_factor_milli,pu.sale_price,pu.sale_price_general,pu.sale_price_reseller,pu.sale_price_agent,pu.purchase_price,pu.is_default_sale,pu.version FROM product_units pu JOIN products p ON p.id=pu.product_id JOIN units u ON u.id=pu.unit_id WHERE pu.product_id=$1 AND p.store_id=$2 ORDER BY pu.conversion_factor_milli`, productID, storeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProductUnit{}
	for rows.Next() {
		var v ProductUnit
		if err = rows.Scan(&v.ID, &v.ProductID, &v.UnitID, &v.UnitCode, &v.UnitName, &v.Barcode, &v.ConversionFactorMilli, &v.SalePrice, &v.SalePriceGeneral, &v.SalePriceReseller, &v.SalePriceAgent, &v.PurchasePrice, &v.IsDefaultSale, &v.Version); err != nil {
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

func productUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func calculateRecipeHPP(totalCostNumerator *big.Int, yieldQuantityMilli int64) (int64, error) {
	if totalCostNumerator == nil || totalCostNumerator.Sign() < 0 || yieldQuantityMilli <= 0 {
		return 0, ErrInvalidRecipe
	}
	hpp := new(big.Int).Quo(new(big.Int).Set(totalCostNumerator), big.NewInt(yieldQuantityMilli))
	if !hpp.IsInt64() {
		return 0, ErrInvalidRecipe
	}
	return hpp.Int64(), nil
}

var _ = pgx.ErrNoRows

// ErrBaseUnitInUse dipakai ketika ganti satuan dasar akan merusak konversi.
var ErrBaseUnitInUse = errors.New("base unit is used by product units")

// UnitAllowsFraction membaca pengaturan pecahan satuan milik toko.
func (r *Repository) UnitAllowsFraction(ctx context.Context, storeID, id string) (bool, error) {
	var allows bool
	err := r.db.QueryRow(ctx, `SELECT allows_fraction FROM units WHERE id=$1 AND store_id=$2`, id, storeID).Scan(&allows)
	return allows, err
}

// ProductUnit membaca satu satuan produk milik toko.
func (r *Repository) ProductUnit(ctx context.Context, storeID, id string) (ProductUnit, error) {
	var v ProductUnit
	err := r.db.QueryRow(ctx, `SELECT pu.id,pu.product_id,pu.unit_id,pu.barcode,pu.conversion_factor_milli,pu.sale_price,pu.sale_price_general,pu.sale_price_reseller,pu.sale_price_agent,pu.purchase_price,pu.is_default_sale,pu.version FROM product_units pu JOIN products p ON p.id=pu.product_id WHERE pu.id=$1 AND p.store_id=$2`, id, storeID).Scan(&v.ID, &v.ProductID, &v.UnitID, &v.Barcode, &v.ConversionFactorMilli, &v.SalePrice, &v.SalePriceGeneral, &v.SalePriceReseller, &v.SalePriceAgent, &v.PurchasePrice, &v.IsDefaultSale, &v.Version)
	return v, err
}

// snapshot membaca satu baris milik toko untuk jejak audit. table selalu
// berasal dari kode, bukan dari input.
func (r *Repository) snapshot(ctx context.Context, table, storeID, id string) (json.RawMessage, error) {
	var row json.RawMessage
	err := r.db.QueryRow(ctx, `SELECT to_jsonb(t) FROM `+table+` t WHERE id=$1 AND store_id=$2`, id, storeID).Scan(&row)
	return row, err
}

// singleDefaultTx menjaga satu satuan jual utama per produk.
func singleDefaultTx(ctx context.Context, tx pgx.Tx, productID, keepID string, isDefault bool) error {
	if !isDefault {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE product_units SET is_default_sale=false WHERE product_id=$1 AND id<>$2 AND is_default_sale`, productID, keepID)
	return err
}

// PriceRule membaca satu aturan harga milik toko.
func (r *Repository) PriceRule(ctx context.Context, storeID, id string) (PriceRule, error) {
	var v PriceRule
	err := r.db.QueryRow(ctx, `SELECT pr.id,pr.product_unit_id,pr.minimum_quantity_milli,pr.price,pr.effective_from,pr.effective_until FROM price_rules pr JOIN product_units pu ON pu.id=pr.product_unit_id WHERE pr.id=$1 AND pu.store_id=$2`, id, storeID).Scan(&v.ID, &v.ProductUnitID, &v.MinimumQuantityMilli, &v.Price, &v.EffectiveFrom, &v.EffectiveUntil)
	return v, err
}

// UpdatePriceRule mengakhiri aturan yang sudah berlaku lalu membuat yang baru,
// sehingga penjualan offline tetap menemukan harga pada waktunya.
func (r *Repository) UpdatePriceRule(ctx context.Context, id string, in PriceRuleInput) (string, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var started bool
	if err = tx.QueryRow(ctx, `SELECT effective_from<=now() FROM price_rules WHERE id=$1 FOR UPDATE`, id).Scan(&started); err != nil {
		return "", err
	}
	if !started {
		if _, err = tx.Exec(ctx, `UPDATE price_rules SET minimum_quantity_milli=$2,price=$3,effective_from=$4,effective_until=$5 WHERE id=$1`, id, in.MinimumQuantityMilli, in.Price, in.EffectiveFrom, in.EffectiveUntil); err != nil {
			return "", err
		}
		return id, tx.Commit(ctx)
	}
	if _, err = tx.Exec(ctx, `UPDATE price_rules SET effective_until=LEAST(effective_until,now()) WHERE id=$1`, id); err != nil {
		return "", err
	}
	var replacement string
	if err = tx.QueryRow(ctx, `INSERT INTO price_rules(product_unit_id,minimum_quantity_milli,price,effective_from,effective_until)
		SELECT product_unit_id,$2,$3,GREATEST($4::timestamptz,now()),$5 FROM price_rules WHERE id=$1 RETURNING id`, id, in.MinimumQuantityMilli, in.Price, in.EffectiveFrom, in.EffectiveUntil).Scan(&replacement); err != nil {
		return "", err
	}
	return replacement, tx.Commit(ctx)
}

func (r *Repository) DeletePriceRule(ctx context.Context, id string) error {
	// Aturan yang sudah pernah berlaku hanya diakhiri.
	_, err := r.db.Exec(ctx, `WITH ended AS (UPDATE price_rules SET effective_until=LEAST(effective_until,now()) WHERE id=$1 AND effective_from<=now() RETURNING id)
		DELETE FROM price_rules WHERE id=$1 AND effective_from>now()`, id)
	return err
}
