package sync

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/sales"
)

var (
	ErrPayloadConflict = errors.New("operation payload conflict")
	ErrInvalidCursor   = errors.New("invalid sync cursor")
)

type Repository struct {
	db        *pgxpool.Pool
	sales     *sales.Repository
	inventory *inventory.Repository
}

func NewRepository(db *pgxpool.Pool, s *sales.Repository, i *inventory.Repository) *Repository {
	return &Repository{db, s, i}
}
func (r *Repository) Process(ctx context.Context, storeID, userID, deviceID, role string, op Operation) OperationResult {
	canonical, _ := json.Marshal(op.Payload)
	sum := sha256.Sum256(canonical)
	hash := hex.EncodeToString(sum[:])
	var oldHash, status string
	var oldResult []byte
	e := r.db.QueryRow(ctx, `SELECT payload_hash,status,result FROM sync_operations WHERE id=$1 OR device_id=$2 AND device_sequence=$3`, op.ID, deviceID, op.DeviceSequence).Scan(&oldHash, &status, &oldResult)
	if e == nil {
		if oldHash != hash {
			return OperationResult{ID: op.ID, DeviceSequence: op.DeviceSequence, Status: "conflict", ErrorCode: "payload_conflict", Message: "ID atau urutan perangkat telah digunakan dengan payload berbeda"}
		}
		var data any
		_ = json.Unmarshal(oldResult, &data)
		return OperationResult{ID: op.ID, DeviceSequence: op.DeviceSequence, Status: status, Replayed: true, Data: data}
	}
	if !errors.Is(e, pgx.ErrNoRows) {
		return OperationResult{ID: op.ID, DeviceSequence: op.DeviceSequence, Status: "failed", ErrorCode: "database_error", Message: "gagal membaca status operasi"}
	}
	_, e = r.db.Exec(ctx, `INSERT INTO sync_operations(id,store_id,device_id,device_sequence,operation,payload,payload_hash,status) VALUES($1,$2,$3,$4,$5,$6,$7,'processing')`, op.ID, storeID, deviceID, op.DeviceSequence, op.Type, op.Payload, hash)
	if e != nil {
		return OperationResult{ID: op.ID, DeviceSequence: op.DeviceSequence, Status: "failed", ErrorCode: "operation_conflict", Message: "operasi sudah diproses"}
	}
	var data any
	var processErr error
	switch op.Type {
	case "sale.create":
		var in sales.CreateInput
		if processErr = json.Unmarshal(op.Payload, &in); processErr == nil {
			in.DeviceSequence = op.DeviceSequence
			in.Approved = role == "owner" || role == "supervisor"
			var replay bool
			data, replay, processErr = r.sales.Create(ctx, storeID, userID, deviceID, in)
			_ = replay
		}
	case "inventory.adjust":
		var in inventory.AdjustmentInput
		if processErr = json.Unmarshal(op.Payload, &in); processErr == nil {
			in.ID = op.ID
			data, processErr = r.inventory.Adjust(ctx, storeID, userID, deviceID, in)
		}
	default:
		processErr = errors.New("unsupported operation")
	}
	resultJSON, _ := json.Marshal(data)
	newStatus := "succeeded"
	errorCode := ""
	message := ""
	if processErr != nil {
		newStatus = "failed"
		errorCode = "operation_failed"
		message = processErr.Error()
	}
	_, _ = r.db.Exec(ctx, `UPDATE sync_operations SET status=$2,result=$3,error_code=NULLIF($4,''),processed_at=now() WHERE id=$1`, op.ID, newStatus, resultJSON, errorCode)
	return OperationResult{ID: op.ID, DeviceSequence: op.DeviceSequence, Status: newStatus, Data: data, ErrorCode: errorCode, Message: message}
}

type pullPosition struct {
	Time time.Time `json:"time"`
	ID   string    `json:"id"`
}

type pullCursor struct {
	Watermark    time.Time    `json:"watermark"`
	Products     pullPosition `json:"products"`
	Customers    pullPosition `json:"customers"`
	Categories   pullPosition `json:"categories"`
	ProductUnits pullPosition `json:"product_units"`
}

const maxUUID = "ffffffff-ffff-ffff-ffff-ffffffffffff"

func initialPullCursor(since time.Time) pullCursor {
	position := pullPosition{Time: since.UTC(), ID: maxUUID}
	return pullCursor{
		Watermark:    time.Now().UTC(),
		Products:     position,
		Customers:    position,
		Categories:   position,
		ProductUnits: position,
	}
}

func decodePullCursor(raw string) (pullCursor, error) {
	if strings.HasPrefix(raw, "v1.") {
		body, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, "v1."))
		if err != nil {
			return pullCursor{}, fmt.Errorf("%w: decode cursor: %v", ErrInvalidCursor, err)
		}
		var cursor pullCursor
		if err := json.Unmarshal(body, &cursor); err != nil {
			return pullCursor{}, fmt.Errorf("%w: parse cursor: %v", ErrInvalidCursor, err)
		}
		if cursor.Watermark.IsZero() {
			return pullCursor{}, ErrInvalidCursor
		}
		return cursor, nil
	}
	since, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return pullCursor{}, fmt.Errorf("%w: parse cursor: %v", ErrInvalidCursor, err)
	}
	return initialPullCursor(since), nil
}

func encodePullCursor(cursor pullCursor) (string, error) {
	body, err := json.Marshal(cursor)
	if err != nil {
		return "", err
	}
	return "v1." + base64.RawURLEncoding.EncodeToString(body), nil
}

func advancePosition(current pullPosition, rows []map[string]any) pullPosition {
	if len(rows) == 0 {
		return current
	}
	last := rows[len(rows)-1]
	updatedAt, ok := last["updated_at"].(time.Time)
	if !ok {
		return current
	}
	return pullPosition{Time: updatedAt.UTC(), ID: fmt.Sprint(last["id"])}
}

func trimSyncRows(rows []map[string]any, limit int) ([]map[string]any, bool) {
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	return rows, hasMore
}

func (r *Repository) Pull(ctx context.Context, storeID, rawCursor string, limit int) (map[string]any, error) {
	cursor, err := decodePullCursor(rawCursor)
	if err != nil {
		return nil, err
	}
	if limit < 1 {
		limit = 200
	}
	if limit > 500 {
		limit = 500
	}
	queryLimit := limit + 1

	products, err := rowsToMaps(ctx, r.db, `
SELECT id,category_id,base_unit_id,sku,barcode,name,brand,product_kind,metadata,
       minimum_stock_milli,track_batch,status,version,updated_at
FROM products
WHERE store_id=$1
  AND (updated_at,id) > ($2,$3::uuid)
  AND updated_at <= $4
ORDER BY updated_at,id
LIMIT $5`, storeID, cursor.Products.Time, cursor.Products.ID, cursor.Watermark, queryLimit)
	if err != nil {
		return nil, err
	}
	products, productsMore := trimSyncRows(products, limit)
	cursor.Products = advancePosition(cursor.Products, products)

	customers, err := rowsToMaps(ctx, r.db, `
SELECT id,code,name,phone,address,credit_limit,blocked,status,version,updated_at
FROM customers
WHERE store_id=$1
  AND (updated_at,id) > ($2,$3::uuid)
  AND updated_at <= $4
ORDER BY updated_at,id
LIMIT $5`, storeID, cursor.Customers.Time, cursor.Customers.ID, cursor.Watermark, queryLimit)
	if err != nil {
		return nil, err
	}
	customers, customersMore := trimSyncRows(customers, limit)
	cursor.Customers = advancePosition(cursor.Customers, customers)

	categories, err := rowsToMaps(ctx, r.db, `
SELECT id,name,status,version,updated_at
FROM categories
WHERE store_id=$1
  AND (updated_at,id) > ($2,$3::uuid)
  AND updated_at <= $4
ORDER BY updated_at,id
LIMIT $5`, storeID, cursor.Categories.Time, cursor.Categories.ID, cursor.Watermark, queryLimit)
	if err != nil {
		return nil, err
	}
	categories, categoriesMore := trimSyncRows(categories, limit)
	cursor.Categories = advancePosition(cursor.Categories, categories)

	productUnits, err := rowsToMaps(ctx, r.db, `
SELECT pu.id,pu.product_id,pu.unit_id,pu.barcode,pu.conversion_factor_milli,
       pu.sale_price,pu.sale_price_general,pu.sale_price_reseller,pu.sale_price_agent,
       pu.purchase_price,pu.is_default_sale,pu.version,pu.updated_at
FROM product_units pu
WHERE pu.store_id=$1
  AND (pu.updated_at,pu.id) > ($2,$3::uuid)
  AND pu.updated_at <= $4
ORDER BY pu.updated_at,pu.id
LIMIT $5`, storeID, cursor.ProductUnits.Time, cursor.ProductUnits.ID, cursor.Watermark, queryLimit)
	if err != nil {
		return nil, err
	}
	productUnits, productUnitsMore := trimSyncRows(productUnits, limit)
	cursor.ProductUnits = advancePosition(cursor.ProductUnits, productUnits)

	units, err := rowsToMaps(ctx, r.db, `SELECT id,code,name,allows_fraction FROM units WHERE store_id=$1 ORDER BY code`, storeID)
	if err != nil {
		return nil, err
	}
	stores, err := rowsToMaps(ctx, r.db, `SELECT id,name,address,phone,timezone,receipt_footer,allow_negative_stock,require_debt_approval,discount_approval_threshold_bps,debt_approval_threshold,version,updated_at FROM stores WHERE id=$1`, storeID)
	if err != nil {
		return nil, err
	}
	var store map[string]any
	if len(stores) > 0 {
		store = stores[0]
	}

	hasMore := productsMore || customersMore || categoriesMore || productUnitsMore
	nextCursor := cursor.Watermark.Add(-time.Microsecond).Format(time.RFC3339Nano)
	if hasMore {
		nextCursor, err = encodePullCursor(cursor)
		if err != nil {
			return nil, err
		}
	}

	return map[string]any{
		"cursor":        nextCursor,
		"has_more":      hasMore,
		"store":         store,
		"products":      products,
		"product_units": productUnits,
		"categories":    categories,
		"units":         units,
		"customers":     customers,
	}, nil
}

func rowsToMaps(ctx context.Context, db *pgxpool.Pool, sql string, args ...any) ([]map[string]any, error) {
	rows, e := db.Query(ctx, sql, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	fields := rows.FieldDescriptions()
	out := []map[string]any{}
	for rows.Next() {
		values, e := rows.Values()
		if e != nil {
			return nil, e
		}
		row := map[string]any{}
		for i, f := range fields {
			row[string(f.Name)] = values[i]
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
func (r *Repository) DeviceHealth(ctx context.Context, storeID string) ([]map[string]any, error) {
	return rowsToMaps(ctx, r.db, `SELECT id,code,name,status,last_sequence,last_sync_at,created_at FROM devices WHERE store_id=$1 ORDER BY name`, storeID)
}
