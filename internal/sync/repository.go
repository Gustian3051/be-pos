package sync

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/pos/backend/internal/platform/maintenance"
	"github.com/pos/backend/internal/platform/parallel"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/audit"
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
	audit     *audit.Logger
	// offlineWindow membatasi seberapa jauh harga offline boleh ditarik mundur.
	offlineWindow time.Duration
}

func NewRepository(db *pgxpool.Pool, s *sales.Repository, i *inventory.Repository, a *audit.Logger, offlineWindow time.Duration) *Repository {
	return &Repository{db, s, i, a, offlineWindow}
}

// priceTime mengembalikan waktu penilaian harga untuk penjualan offline.
func (r *Repository) priceTime(businessAt, firstSeen time.Time) time.Time {
	now := time.Now().UTC()
	// Batas dihitung dari penerimaan pertama agar harga tidak bergeser saat
	// operasi diulang jauh kemudian.
	earliest := firstSeen.Add(-r.offlineWindow)
	switch {
	case businessAt.IsZero() || businessAt.After(now):
		return now
	case businessAt.Before(earliest):
		return earliest
	}
	return businessAt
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
	Deleted      pullPosition `json:"deleted"`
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
		Deleted:      position,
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
		// Kursor dari versi lama belum memuat posisi penghapusan.
		if cursor.Deleted.ID == "" {
			cursor.Deleted = pullPosition{ID: maxUUID}
		}
		for _, position := range []pullPosition{cursor.Products, cursor.Customers, cursor.Categories, cursor.ProductUnits, cursor.Deleted} {
			if _, err := uuid.Parse(position.ID); err != nil {
				return pullCursor{}, ErrInvalidCursor
			}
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

// pullOverlap menarik ulang sedikit data lama: transaksi yang commit setelah
// watermark diambil masih terbaca pada tarikan berikutnya.
const pullOverlap = time.Minute

// pullConcurrency membatasi koneksi yang dipakai satu Pull agar beberapa Pull
// bersamaan tidak menghabiskan pool milik transaksi kasir.
const pullConcurrency = 4

func (r *Repository) Pull(ctx context.Context, storeID, rawCursor string, limit int, permissions []string) (map[string]any, error) {
	cursor, err := decodePullCursor(rawCursor)
	if err != nil {
		return nil, err
	}
	// Penghapusan lama sudah dibersihkan: perangkat harus mulai dari awal.
	// Tahun 1970 adalah tarikan pertama.
	seen := cursor.Watermark
	if !strings.HasPrefix(rawCursor, "v1.") {
		seen = cursor.Products.Time
	}
	if seen.Year() > 1970 && time.Since(seen) > maintenance.TombstoneRetention {
		return nil, ErrInvalidCursor
	}
	// Watermark baru memakai jam database, sumber updated_at.
	if !strings.HasPrefix(rawCursor, "v1.") {
		if err = r.db.QueryRow(ctx, `SELECT now()`).Scan(&cursor.Watermark); err != nil {
			return nil, err
		}
	}
	if limit < 1 {
		limit = 200
	}
	if limit > 500 {
		limit = 500
	}
	queryLimit := limit + 1
	var products, customers, categories, productUnits, deleted, units, priceRules, stores []map[string]any
	var productsMore, customersMore, categoriesMore, productUnitsMore, deletedMore bool
	watermark := cursor.Watermark

	// Tiap pekerjaan hanya menulis variabel dan posisi kursornya sendiri.
	paged := func(out *[]map[string]any, more *bool, position *pullPosition, query string) func(context.Context) error {
		return func(ctx context.Context) error {
			rows, err := rowsToMaps(ctx, r.db, query, storeID, position.Time, position.ID, watermark, queryLimit)
			if err != nil {
				return err
			}
			*out, *more = trimSyncRows(rows, limit)
			*position = advancePosition(*position, *out)
			return nil
		}
	}
	list := func(out *[]map[string]any, query string, args ...any) func(context.Context) error {
		return func(ctx context.Context) (err error) {
			*out, err = rowsToMaps(ctx, r.db, query, args...)
			return err
		}
	}
	err = parallel.Run(ctx, pullConcurrency,
		paged(&products, &productsMore, &cursor.Products, `
SELECT id,category_id,base_unit_id,sku,barcode,name,brand,product_kind,metadata,
       minimum_stock_milli,track_batch,status,version,updated_at,
       CASE WHEN image_key='' THEN '' ELSE '/api/v1/products/'||id||'/image?v='||md5(image_key) END AS image_url
FROM products
WHERE store_id=$1
  AND (updated_at,id) > ($2,$3::uuid)
  AND updated_at <= $4
ORDER BY updated_at,id
LIMIT $5`),
		paged(&customers, &customersMore, &cursor.Customers, `
SELECT id,code,name,phone,address,credit_limit,blocked,status,version,updated_at
FROM customers
WHERE store_id=$1
  AND (updated_at,id) > ($2,$3::uuid)
  AND updated_at <= $4
ORDER BY updated_at,id
LIMIT $5`),
		paged(&categories, &categoriesMore, &cursor.Categories, `
SELECT id,name,status,version,updated_at
FROM categories
WHERE store_id=$1
  AND (updated_at,id) > ($2,$3::uuid)
  AND updated_at <= $4
ORDER BY updated_at,id
LIMIT $5`),
		paged(&productUnits, &productUnitsMore, &cursor.ProductUnits, `
SELECT pu.id,pu.product_id,pu.unit_id,pu.barcode,pu.conversion_factor_milli,
       pu.sale_price,pu.sale_price_general,pu.sale_price_reseller,pu.sale_price_agent,
       pu.purchase_price,pu.is_default_sale,pu.version,pu.updated_at
FROM product_units pu
WHERE pu.store_id=$1
  AND (pu.updated_at,pu.id) > ($2,$3::uuid)
  AND pu.updated_at <= $4
ORDER BY pu.updated_at,pu.id
LIMIT $5`),
		paged(&deleted, &deletedMore, &cursor.Deleted, `SELECT id,entity,entity_id,deleted_at AS updated_at FROM sync_tombstones
WHERE store_id=$1 AND (deleted_at,id) > ($2,$3::uuid) AND deleted_at <= $4
ORDER BY deleted_at,id LIMIT $5`),
		list(&units, `SELECT id,code,name,allows_fraction FROM units WHERE store_id=$1 ORDER BY code`, storeID),
		// Aturan harga yang masih relevan untuk transaksi offline.
		list(&priceRules, `SELECT pr.id::text AS id,pr.product_unit_id::text AS product_unit_id,pr.minimum_quantity_milli,pr.price,pr.effective_from,pr.effective_until
FROM price_rules pr JOIN product_units pu ON pu.id=pr.product_unit_id
WHERE pu.store_id=$1 AND (pr.effective_until IS NULL OR pr.effective_until>$2)
ORDER BY pr.product_unit_id,pr.minimum_quantity_milli,pr.effective_from`, storeID, time.Now().UTC().Add(-r.offlineWindow)),
		list(&stores, `SELECT id,name,address,phone,timezone,receipt_footer,allow_negative_stock,require_debt_approval,discount_approval_threshold_bps,debt_approval_threshold,version,updated_at,CASE WHEN logo_key='' THEN '' ELSE '/api/v1/admin/store/logo?v='||md5(logo_key) END AS logo_url FROM stores WHERE id=$1`, storeID),
	)
	if err != nil {
		return nil, err
	}

	// S18: data hanya dikirim sesuai izin pengguna.
	if !auth.HasPermission(permissions, "customer.read") {
		customers, customersMore = []map[string]any{}, false
	}
	if !auth.HasPermission(permissions, "product.manage") && !auth.HasPermission(permissions, "purchase.manage") {
		for _, row := range productUnits {
			row["purchase_price"] = int64(0)
		}
	}
	var store map[string]any
	if len(stores) > 0 {
		store = stores[0]
	}

	hasMore := productsMore || customersMore || categoriesMore || productUnitsMore || deletedMore
	nextCursor := cursor.Watermark.Add(-pullOverlap).UTC().Format(time.RFC3339Nano)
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
		"price_rules":   priceRules,
		"deleted":       deleted,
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
			// pgx memberi uuid sebagai [16]byte; klien (dan kursor) butuh teks.
			if id, ok := values[i].([16]byte); ok {
				values[i] = uuid.UUID(id).String()
			}
			row[string(f.Name)] = values[i]
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
func (r *Repository) DeviceHealth(ctx context.Context, storeID string) ([]map[string]any, error) {
	return rowsToMaps(ctx, r.db, `SELECT id::text AS id,code,name,status,last_sequence,last_sync_at,created_at FROM devices WHERE store_id=$1 ORDER BY name`, storeID)
}
