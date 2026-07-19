package seed

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/business"
)

const GrocerySeedSource = "grocery_products_500"

type GroceryProduct struct {
	SKU               string
	Barcode           string
	Name              string
	Brand             string
	Category          string
	BaseUnitCode      string
	MinimumStock      int64
	SalePriceGeneral  int64
	SalePriceReseller int64
	SalePriceAgent    int64
	PurchasePrice     int64
	TrackBatch        bool
}

type Store struct {
	ID           string
	Name         string
	BusinessType string
}

type Result struct {
	Created int
	Updated int
}

func LoadGroceryProducts(reader io.Reader) ([]GroceryProduct, error) {
	csvReader := csv.NewReader(reader)
	csvReader.TrimLeadingSpace = true
	records, err := csvReader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("read grocery seed csv: %w", err)
	}
	if len(records) < 2 {
		return nil, errors.New("grocery seed csv is empty")
	}

	header := map[string]int{}
	for index, name := range records[0] {
		header[strings.TrimSpace(name)] = index
	}
	required := []string{
		"sku", "barcode", "name", "brand", "category", "base_unit_code",
		"minimum_stock", "sale_price_general", "sale_price_reseller",
		"sale_price_agent", "purchase_price", "track_batch",
	}
	for _, name := range required {
		if _, ok := header[name]; !ok {
			return nil, fmt.Errorf("grocery seed csv column %q is missing", name)
		}
	}

	products := make([]GroceryProduct, 0, len(records)-1)
	seenSKU := map[string]struct{}{}
	seenBarcode := map[string]struct{}{}
	for rowIndex, record := range records[1:] {
		rowNumber := rowIndex + 2
		value := func(name string) string {
			index := header[name]
			if index >= len(record) {
				return ""
			}
			return strings.TrimSpace(record[index])
		}
		parseInt := func(name string) (int64, error) {
			parsed, parseErr := strconv.ParseInt(value(name), 10, 64)
			if parseErr != nil || parsed < 0 {
				return 0, fmt.Errorf("row %d column %s must be a non-negative integer", rowNumber, name)
			}
			return parsed, nil
		}

		minimumStock, err := parseInt("minimum_stock")
		if err != nil {
			return nil, err
		}
		general, err := parseInt("sale_price_general")
		if err != nil {
			return nil, err
		}
		reseller, err := parseInt("sale_price_reseller")
		if err != nil {
			return nil, err
		}
		agent, err := parseInt("sale_price_agent")
		if err != nil {
			return nil, err
		}
		purchase, err := parseInt("purchase_price")
		if err != nil {
			return nil, err
		}
		trackBatch, err := strconv.ParseBool(value("track_batch"))
		if err != nil {
			return nil, fmt.Errorf("row %d column track_batch must be true or false", rowNumber)
		}

		product := GroceryProduct{
			SKU:               strings.ToUpper(value("sku")),
			Barcode:           value("barcode"),
			Name:              value("name"),
			Brand:             value("brand"),
			Category:          value("category"),
			BaseUnitCode:      strings.ToUpper(value("base_unit_code")),
			MinimumStock:      minimumStock,
			SalePriceGeneral:  general,
			SalePriceReseller: reseller,
			SalePriceAgent:    agent,
			PurchasePrice:     purchase,
			TrackBatch:        trackBatch,
		}
		if product.SKU == "" || product.Barcode == "" || product.Name == "" || product.Category == "" || product.BaseUnitCode == "" {
			return nil, fmt.Errorf("row %d has an empty required value", rowNumber)
		}
		if product.SalePriceAgent > product.SalePriceReseller || product.SalePriceReseller > product.SalePriceGeneral {
			return nil, fmt.Errorf("row %d prices must follow agent <= reseller <= general", rowNumber)
		}
		if product.PurchasePrice > product.SalePriceGeneral {
			return nil, fmt.Errorf("row %d purchase price cannot exceed general sale price", rowNumber)
		}
		if _, exists := seenSKU[product.SKU]; exists {
			return nil, fmt.Errorf("duplicate sku %q", product.SKU)
		}
		if _, exists := seenBarcode[product.Barcode]; exists {
			return nil, fmt.Errorf("duplicate barcode %q", product.Barcode)
		}
		seenSKU[product.SKU] = struct{}{}
		seenBarcode[product.Barcode] = struct{}{}
		products = append(products, product)
	}
	return products, nil
}

func ResolveStore(ctx context.Context, db *pgxpool.Pool, storeID, ownerUsername string) (Store, error) {
	storeID = strings.TrimSpace(storeID)
	ownerUsername = strings.TrimSpace(ownerUsername)
	if storeID != "" {
		var store Store
		err := db.QueryRow(ctx, `SELECT id,name,business_type FROM stores WHERE id=$1`, storeID).
			Scan(&store.ID, &store.Name, &store.BusinessType)
		if err != nil {
			return Store{}, fmt.Errorf("find store by id: %w", err)
		}
		return store, nil
	}
	if ownerUsername == "" {
		return Store{}, errors.New("store id or owner username is required")
	}

	rows, err := db.Query(ctx, `SELECT s.id,s.name,s.business_type
		FROM stores s
		JOIN users u ON u.store_id=s.id
		JOIN roles r ON r.id=u.role_id
		WHERE lower(u.username)=lower($1) AND r.code='owner'
		ORDER BY s.created_at`, ownerUsername)
	if err != nil {
		return Store{}, fmt.Errorf("find store by owner username: %w", err)
	}
	defer rows.Close()
	stores := []Store{}
	for rows.Next() {
		var store Store
		if err = rows.Scan(&store.ID, &store.Name, &store.BusinessType); err != nil {
			return Store{}, err
		}
		stores = append(stores, store)
	}
	if err = rows.Err(); err != nil {
		return Store{}, err
	}
	if len(stores) == 0 {
		return Store{}, fmt.Errorf("owner username %q was not found", ownerUsername)
	}
	if len(stores) > 1 {
		return Store{}, fmt.Errorf("owner username %q belongs to more than one store; use -store-id", ownerUsername)
	}
	return stores[0], nil
}

func SeedGroceryProducts(ctx context.Context, db *pgxpool.Pool, store Store, products []GroceryProduct) (Result, error) {
	if store.BusinessType != business.TypeGrocery {
		return Result{}, fmt.Errorf("store %q uses business type %q; grocery seed is only for grocery stores", store.Name, store.BusinessType)
	}
	if len(products) == 0 {
		return Result{}, errors.New("no grocery products to seed")
	}

	tx, err := db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback(ctx)

	profile, _ := business.ProfileFor(business.TypeGrocery)
	for _, category := range profile.Categories {
		if _, err = tx.Exec(ctx, `INSERT INTO categories(store_id,name) VALUES($1,$2) ON CONFLICT(store_id,name) DO NOTHING`, store.ID, category); err != nil {
			return Result{}, err
		}
	}
	for _, unit := range profile.Units {
		if _, err = tx.Exec(ctx, `INSERT INTO units(store_id,code,name,allows_fraction) VALUES($1,$2,$3,$4) ON CONFLICT(store_id,code) DO NOTHING`, store.ID, unit.Code, unit.Name, unit.AllowsFraction); err != nil {
			return Result{}, err
		}
	}

	categoryIDs, err := loadCategoryIDs(ctx, tx, store.ID)
	if err != nil {
		return Result{}, err
	}
	unitIDs, err := loadUnitIDs(ctx, tx, store.ID)
	if err != nil {
		return Result{}, err
	}
	existing, err := loadExistingSeedProducts(ctx, tx, store.ID)
	if err != nil {
		return Result{}, err
	}

	result := Result{}
	for _, product := range products {
		categoryID, ok := categoryIDs[product.Category]
		if !ok {
			return Result{}, fmt.Errorf("category %q is not available for store", product.Category)
		}
		unitID, ok := unitIDs[product.BaseUnitCode]
		if !ok {
			return Result{}, fmt.Errorf("unit %q is not available for store", product.BaseUnitCode)
		}
		if source, found := existing[product.SKU]; found && source != GrocerySeedSource {
			return Result{}, fmt.Errorf("sku %s already belongs to a non-seed product", product.SKU)
		}

		var productID string
		err = tx.QueryRow(ctx, `INSERT INTO products(
			store_id,category_id,base_unit_id,sku,barcode,name,brand,product_kind,metadata,
			minimum_stock_milli,track_batch,status
		) VALUES($1,$2,$3,$4,$5,$6,$7,'stock',jsonb_build_object('seed_source',$8::text,'seed_version',1),$9,$10,'active')
		ON CONFLICT(store_id,sku) DO UPDATE SET
			category_id=EXCLUDED.category_id,
			base_unit_id=EXCLUDED.base_unit_id,
			barcode=EXCLUDED.barcode,
			name=EXCLUDED.name,
			brand=EXCLUDED.brand,
			metadata=products.metadata || EXCLUDED.metadata,
			minimum_stock_milli=EXCLUDED.minimum_stock_milli,
			track_batch=EXCLUDED.track_batch,
			status='active'
		RETURNING id`, store.ID, categoryID, unitID, product.SKU, product.Barcode, product.Name,
			product.Brand, GrocerySeedSource, product.MinimumStock*1000, product.TrackBatch).Scan(&productID)
		if err != nil {
			return Result{}, fmt.Errorf("upsert product %s: %w", product.SKU, err)
		}

		if _, found := existing[product.SKU]; found {
			result.Updated++
		} else {
			result.Created++
		}
		if _, err = tx.Exec(ctx, `INSERT INTO product_costs(product_id,last_cost_per_base_milli,average_cost_per_base_milli)
			VALUES($1,$2,$2)
			ON CONFLICT(product_id) DO UPDATE SET
				last_cost_per_base_milli=EXCLUDED.last_cost_per_base_milli,
				average_cost_per_base_milli=EXCLUDED.average_cost_per_base_milli,
				updated_at=now()`, productID, product.PurchasePrice); err != nil {
			return Result{}, fmt.Errorf("upsert product cost %s: %w", product.SKU, err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO product_units(
			store_id,product_id,unit_id,barcode,conversion_factor_milli,sale_price,
			sale_price_general,sale_price_reseller,sale_price_agent,purchase_price,is_default_sale
		) VALUES($1,$2,$3,$4,1000,$5,$5,$6,$7,$8,true)
		ON CONFLICT(product_id,unit_id) DO UPDATE SET
			barcode=EXCLUDED.barcode,
			conversion_factor_milli=1000,
			sale_price=EXCLUDED.sale_price,
			sale_price_general=EXCLUDED.sale_price_general,
			sale_price_reseller=EXCLUDED.sale_price_reseller,
			sale_price_agent=EXCLUDED.sale_price_agent,
			purchase_price=EXCLUDED.purchase_price,
			is_default_sale=true`, store.ID, productID, unitID, product.Barcode,
			product.SalePriceGeneral, product.SalePriceReseller, product.SalePriceAgent, product.PurchasePrice); err != nil {
			return Result{}, fmt.Errorf("upsert product unit %s: %w", product.SKU, err)
		}
	}

	if err = tx.Commit(ctx); err != nil {
		return Result{}, err
	}
	return result, nil
}

func loadCategoryIDs(ctx context.Context, tx pgx.Tx, storeID string) (map[string]string, error) {
	rows, err := tx.Query(ctx, `SELECT name,id FROM categories WHERE store_id=$1`, storeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var name, id string
		if err = rows.Scan(&name, &id); err != nil {
			return nil, err
		}
		result[name] = id
	}
	return result, rows.Err()
}

func loadUnitIDs(ctx context.Context, tx pgx.Tx, storeID string) (map[string]string, error) {
	rows, err := tx.Query(ctx, `SELECT code,id FROM units WHERE store_id=$1`, storeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var code, id string
		if err = rows.Scan(&code, &id); err != nil {
			return nil, err
		}
		result[code] = id
	}
	return result, rows.Err()
}

func loadExistingSeedProducts(ctx context.Context, tx pgx.Tx, storeID string) (map[string]string, error) {
	rows, err := tx.Query(ctx, `SELECT sku,COALESCE(metadata->>'seed_source','') FROM products WHERE store_id=$1 AND sku LIKE 'GRC-%'`, storeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var sku, source string
		if err = rows.Scan(&sku, &source); err != nil {
			return nil, err
		}
		result[sku] = source
	}
	return result, rows.Err()
}
