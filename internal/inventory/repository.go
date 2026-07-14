package inventory

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNegativeStock = errors.New("negative stock is not allowed")
var ErrInvalidMovement = errors.New("invalid movement")

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

func (r *Repository) ListBalances(ctx context.Context, storeID, query string, lowOnly bool, limit, offset int) ([]Balance, error) {
	rows, err := r.db.Query(ctx, `SELECT p.id,p.sku,p.name,u.code,COALESCE(sum(sm.quantity_milli),0)::bigint,p.minimum_stock_milli,p.track_batch FROM products p JOIN units u ON u.id=p.base_unit_id LEFT JOIN stock_movements sm ON sm.product_id=p.id WHERE p.store_id=$1 AND ($2='' OR p.name ILIKE '%'||$2||'%' OR p.sku ILIKE '%'||$2||'%') GROUP BY p.id,u.code HAVING NOT $3 OR COALESCE(sum(sm.quantity_milli),0)<=p.minimum_stock_milli ORDER BY p.name LIMIT $4 OFFSET $5`, storeID, query, lowOnly, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Balance{}
	for rows.Next() {
		var v Balance
		if err = rows.Scan(&v.ProductID, &v.SKU, &v.Name, &v.Unit, &v.QuantityMilli, &v.MinimumStockMilli, &v.TrackBatch); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *Repository) Card(ctx context.Context, storeID, productID string, limit, offset int) ([]Movement, error) {
	rows, err := r.db.Query(ctx, `SELECT sm.id,sm.product_id,sm.batch_id,sm.device_id,sm.movement_type,sm.quantity_milli,sm.balance_after_milli,sm.reference_type,sm.reference_id,sm.reason,sm.occurred_at,sm.created_by,sm.created_at FROM stock_movements sm JOIN products p ON p.id=sm.product_id WHERE sm.product_id=$1 AND p.store_id=$2 ORDER BY sm.occurred_at DESC,sm.created_at DESC LIMIT $3 OFFSET $4`, productID, storeID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Movement{}
	for rows.Next() {
		var v Movement
		if err = rows.Scan(&v.ID, &v.ProductID, &v.BatchID, &v.DeviceID, &v.MovementType, &v.QuantityMilli, &v.BalanceAfterMilli, &v.ReferenceType, &v.ReferenceID, &v.Reason, &v.OccurredAt, &v.CreatedBy, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r *Repository) Adjust(ctx context.Context, storeID, userID, deviceID string, in AdjustmentInput) (Movement, error) {
	if (in.MovementType == "damage" || in.MovementType == "loss" || in.MovementType == "personal_use") && in.QuantityMilli >= 0 {
		return Movement{}, ErrInvalidMovement
	}
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return Movement{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, in.ProductID); err != nil {
		return Movement{}, err
	}
	var current int64
	var allowNegative, trackBatch bool
	if err = tx.QueryRow(ctx, `SELECT COALESCE(sum(sm.quantity_milli),0)::bigint,s.allow_negative_stock,p.track_batch FROM products p JOIN stores s ON s.id=p.store_id LEFT JOIN stock_movements sm ON sm.product_id=p.id WHERE p.id=$1 AND p.store_id=$2 GROUP BY s.allow_negative_stock,p.track_batch`, in.ProductID, storeID).Scan(&current, &allowNegative, &trackBatch); err != nil {
		return Movement{}, err
	}
	if trackBatch && in.BatchNumber == "" {
		return Movement{}, ErrInvalidMovement
	}
	next := current + in.QuantityMilli
	if next < 0 && !allowNegative {
		return Movement{}, ErrNegativeStock
	}
	occurred := in.OccurredAt
	if occurred.IsZero() {
		occurred = time.Now().UTC()
	}
	var batchID *string
	if in.BatchNumber != "" {
		var id string
		if in.QuantityMilli < 0 {
			err = tx.QueryRow(ctx, `UPDATE stock_batches SET quantity_milli=quantity_milli+$4,expires_on=COALESCE($5,expires_on) WHERE store_id=$1 AND product_id=$2 AND batch_number=$3 AND quantity_milli+$4>=0 RETURNING id`, storeID, in.ProductID, in.BatchNumber, in.QuantityMilli, in.ExpiresOn).Scan(&id)
		} else {
			err = tx.QueryRow(ctx, `INSERT INTO stock_batches(store_id,product_id,batch_number,expires_on,quantity_milli) VALUES($1,$2,$3,$4,$5) ON CONFLICT(store_id,product_id,batch_number) DO UPDATE SET quantity_milli=stock_batches.quantity_milli+EXCLUDED.quantity_milli,expires_on=COALESCE(EXCLUDED.expires_on,stock_batches.expires_on) RETURNING id`, storeID, in.ProductID, in.BatchNumber, in.ExpiresOn, in.QuantityMilli).Scan(&id)
		}
		if err != nil {
			return Movement{}, err
		}
		batchID = &id
	}
	var v Movement
	err = tx.QueryRow(ctx, `INSERT INTO stock_movements(id,store_id,product_id,batch_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reason,occurred_at,created_by) VALUES($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,'manual',$9,$10,$11) RETURNING id,product_id,batch_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reference_id,reason,occurred_at,created_by,created_at`, in.ID, storeID, in.ProductID, batchID, deviceID, in.MovementType, in.QuantityMilli, next, in.Reason, occurred, userID).Scan(&v.ID, &v.ProductID, &v.BatchID, &v.DeviceID, &v.MovementType, &v.QuantityMilli, &v.BalanceAfterMilli, &v.ReferenceType, &v.ReferenceID, &v.Reason, &v.OccurredAt, &v.CreatedBy, &v.CreatedAt)
	if err != nil {
		return Movement{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Movement{}, err
	}
	return v, nil
}

func (r *Repository) CreateOpname(ctx context.Context, storeID, userID, notes string, items []OpnameItemInput) (string, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var id string
	if err = tx.QueryRow(ctx, `INSERT INTO stock_opnames(store_id,notes,created_by) VALUES($1,$2,$3) RETURNING id`, storeID, notes, userID).Scan(&id); err != nil {
		return "", err
	}
	for _, item := range items {
		var current int64
		err = tx.QueryRow(ctx, `SELECT COALESCE(sum(sm.quantity_milli),0)::bigint FROM products p LEFT JOIN stock_movements sm ON sm.product_id=p.id WHERE p.id=$1 AND p.store_id=$2 GROUP BY p.id`, item.ProductID, storeID).Scan(&current)
		if err != nil {
			return "", err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO stock_opname_items(opname_id,product_id,system_quantity_milli,physical_quantity_milli,difference_milli) VALUES($1,$2,$3,$4,$5)`, id, item.ProductID, current, item.PhysicalQuantityMilli, item.PhysicalQuantityMilli-current); err != nil {
			return "", err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return "", err
	}
	return id, nil
}

func (r *Repository) ConfirmOpname(ctx context.Context, storeID, userID, deviceID, opnameID string) error {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE stock_opnames SET status='confirmed',confirmed_by=$3,confirmed_at=now() WHERE id=$1 AND store_id=$2 AND status='draft'`, opnameID, storeID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	rows, err := tx.Query(ctx, `SELECT product_id,physical_quantity_milli FROM stock_opname_items WHERE opname_id=$1 ORDER BY product_id`, opnameID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type row struct {
		product  string
		physical int64
	}
	var items []row
	for rows.Next() {
		var v row
		if err = rows.Scan(&v.product, &v.physical); err != nil {
			return err
		}
		items = append(items, v)
	}
	rows.Close()
	for _, v := range items {
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, v.product); err != nil {
			return err
		}
		var current int64
		if err = tx.QueryRow(ctx, `SELECT COALESCE(sum(quantity_milli),0)::bigint FROM stock_movements WHERE product_id=$1`, v.product).Scan(&current); err != nil {
			return err
		}
		diff := v.physical - current
		if _, err = tx.Exec(ctx, `UPDATE stock_opname_items SET system_quantity_milli=$3,difference_milli=$4 WHERE opname_id=$1 AND product_id=$2`, opnameID, v.product, current, diff); err != nil {
			return err
		}
		if diff == 0 {
			continue
		}
		if _, err = tx.Exec(ctx, `INSERT INTO stock_movements(id,store_id,product_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reference_id,reason,occurred_at,created_by) VALUES($1,$2,$3,NULLIF($4,'')::uuid,'opname',$5,$6,'stock_opname',$7,'Penyesuaian hasil stok opname',now(),$8)`, uuid.NewString(), storeID, v.product, deviceID, diff, v.physical, opnameID, userID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
