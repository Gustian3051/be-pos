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
	rows, err := r.db.Query(ctx, `SELECT p.id,p.sku,p.name,u.code,COALESCE(balance.balance_after_milli,0)::bigint,p.minimum_stock_milli,p.track_batch FROM products p JOIN units u ON u.id=p.base_unit_id LEFT JOIN LATERAL (SELECT sm.balance_after_milli FROM stock_movements sm WHERE sm.product_id=p.id ORDER BY sm.created_at DESC,sm.id DESC LIMIT 1) balance ON true WHERE p.store_id=$1 AND p.product_kind NOT IN ('menu','service') AND ($2='' OR p.name ILIKE '%'||$2||'%' OR p.sku ILIKE '%'||$2||'%') AND (NOT $3 OR COALESCE(balance.balance_after_milli,0)<=p.minimum_stock_milli) ORDER BY p.name LIMIT $4 OFFSET $5`, storeID, query, lowOnly, limit, offset)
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
	rows, err := r.db.Query(ctx, `SELECT sm.id,sm.product_id,sm.product_unit_id,u.name,sm.unit_quantity_milli,sm.batch_id,sm.device_id,sm.movement_type,sm.quantity_milli,sm.balance_after_milli,sm.reference_type,sm.reference_id,sm.reason,sm.occurred_at,sm.created_by,sm.created_at FROM stock_movements sm JOIN products p ON p.id=sm.product_id LEFT JOIN product_units pu ON pu.id=sm.product_unit_id LEFT JOIN units u ON u.id=pu.unit_id WHERE sm.product_id=$1 AND p.store_id=$2 ORDER BY sm.occurred_at DESC,sm.created_at DESC LIMIT $3 OFFSET $4`, productID, storeID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Movement{}
	for rows.Next() {
		var v Movement
		if err = rows.Scan(&v.ID, &v.ProductID, &v.ProductUnitID, &v.UnitName, &v.UnitQuantityMilli, &v.BatchID, &v.DeviceID, &v.MovementType, &v.QuantityMilli, &v.BalanceAfterMilli, &v.ReferenceType, &v.ReferenceID, &v.Reason, &v.OccurredAt, &v.CreatedBy, &v.CreatedAt); err != nil {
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

	adjustmentQuantityMilli := in.QuantityMilli
	var productUnitID *string
	var unitQuantityMilli *int64
	var trackBatch bool
	if in.ProductUnitID != "" {
		var factor int64
		err = tx.QueryRow(ctx, `SELECT pu.conversion_factor_milli,p.track_batch FROM product_units pu JOIN products p ON p.id=pu.product_id WHERE pu.id=$1 AND pu.product_id=$2 AND p.store_id=$3 AND p.status='active'`, in.ProductUnitID, in.ProductID, storeID).Scan(&factor, &trackBatch)
		if errors.Is(err, pgx.ErrNoRows) {
			return Movement{}, ErrInvalidMovement
		}
		if err != nil {
			return Movement{}, err
		}
		adjustmentQuantityMilli = in.QuantityMilli * factor / 1000
		if adjustmentQuantityMilli == 0 {
			return Movement{}, ErrInvalidMovement
		}
		productUnitID = &in.ProductUnitID
		unitQuantityMilli = &in.QuantityMilli
	} else {
		if err = tx.QueryRow(ctx, `SELECT track_batch FROM products WHERE id=$1 AND store_id=$2 AND status='active'`, in.ProductID, storeID).Scan(&trackBatch); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return Movement{}, ErrInvalidMovement
			}
			return Movement{}, err
		}
	}

	var current int64
	var allowNegative bool
	if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT sm.balance_after_milli FROM stock_movements sm WHERE sm.product_id=p.id ORDER BY sm.created_at DESC,sm.id DESC LIMIT 1),0)::bigint,s.allow_negative_stock FROM products p JOIN stores s ON s.id=p.store_id WHERE p.id=$1 AND p.store_id=$2`, in.ProductID, storeID).Scan(&current, &allowNegative); err != nil {
		return Movement{}, err
	}
	if trackBatch && in.BatchNumber == "" {
		return Movement{}, ErrInvalidMovement
	}
	next := current + adjustmentQuantityMilli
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
		if adjustmentQuantityMilli < 0 {
			err = tx.QueryRow(ctx, `UPDATE stock_batches SET quantity_milli=quantity_milli+$4,expires_on=COALESCE($5,expires_on) WHERE store_id=$1 AND product_id=$2 AND batch_number=$3 AND quantity_milli+$4>=0 RETURNING id`, storeID, in.ProductID, in.BatchNumber, adjustmentQuantityMilli, in.ExpiresOn).Scan(&id)
		} else {
			err = tx.QueryRow(ctx, `INSERT INTO stock_batches(store_id,product_id,batch_number,expires_on,quantity_milli) VALUES($1,$2,$3,$4,$5) ON CONFLICT(store_id,product_id,batch_number) DO UPDATE SET quantity_milli=stock_batches.quantity_milli+EXCLUDED.quantity_milli,expires_on=COALESCE(EXCLUDED.expires_on,stock_batches.expires_on) RETURNING id`, storeID, in.ProductID, in.BatchNumber, in.ExpiresOn, adjustmentQuantityMilli).Scan(&id)
		}
		if err != nil {
			return Movement{}, err
		}
		batchID = &id
	}
	var v Movement
	err = tx.QueryRow(ctx, `INSERT INTO stock_movements(id,store_id,product_id,product_unit_id,unit_quantity_milli,batch_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reason,occurred_at,created_by) VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,'')::uuid,$8,$9,$10,'manual',$11,$12,$13) RETURNING id,product_id,product_unit_id,(SELECT u.name FROM product_units pu JOIN units u ON u.id=pu.unit_id WHERE pu.id=stock_movements.product_unit_id),unit_quantity_milli,batch_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reference_id,reason,occurred_at,created_by,created_at`, in.ID, storeID, in.ProductID, productUnitID, unitQuantityMilli, batchID, deviceID, in.MovementType, adjustmentQuantityMilli, next, in.Reason, occurred, userID).Scan(&v.ID, &v.ProductID, &v.ProductUnitID, &v.UnitName, &v.UnitQuantityMilli, &v.BatchID, &v.DeviceID, &v.MovementType, &v.QuantityMilli, &v.BalanceAfterMilli, &v.ReferenceType, &v.ReferenceID, &v.Reason, &v.OccurredAt, &v.CreatedBy, &v.CreatedAt)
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
	if len(items) == 0 {
		rows, queryErr := tx.Query(ctx, `SELECT p.id,COALESCE((SELECT sm.balance_after_milli FROM stock_movements sm WHERE sm.product_id=p.id ORDER BY sm.created_at DESC,sm.id DESC LIMIT 1),0)::bigint FROM products p WHERE p.store_id=$1 AND p.status='active' AND p.product_kind NOT IN ('menu','service') ORDER BY p.name`, storeID)
		if queryErr != nil {
			return "", queryErr
		}
		defer rows.Close()
		for rows.Next() {
			var productID string
			var current int64
			if err = rows.Scan(&productID, &current); err != nil {
				return "", err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO stock_opname_items(opname_id,product_id,system_quantity_milli,physical_quantity_milli,difference_milli) VALUES($1,$2,$3,$3,0)`, id, productID, current); err != nil {
				return "", err
			}
		}
		if err = rows.Err(); err != nil {
			return "", err
		}
	} else {
		for _, item := range items {
			var current int64
			err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT sm.balance_after_milli FROM stock_movements sm WHERE sm.product_id=p.id ORDER BY sm.created_at DESC,sm.id DESC LIMIT 1),0)::bigint FROM products p WHERE p.id=$1 AND p.store_id=$2`, item.ProductID, storeID).Scan(&current)
			if err != nil {
				return "", err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO stock_opname_items(opname_id,product_id,system_quantity_milli,physical_quantity_milli,difference_milli) VALUES($1,$2,$3,$4,$5)`, id, item.ProductID, current, item.PhysicalQuantityMilli, item.PhysicalQuantityMilli-current); err != nil {
				return "", err
			}
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return "", err
	}
	return id, nil
}

func reconcileOpnameBatchTx(ctx context.Context, tx pgx.Tx, storeID, productID, opnameID string, diff int64) error {
	var trackBatch bool
	if err := tx.QueryRow(ctx, `SELECT track_batch FROM products WHERE id=$1 AND store_id=$2`, productID, storeID).Scan(&trackBatch); err != nil {
		return err
	}
	if !trackBatch || diff == 0 {
		return nil
	}
	if diff > 0 {
		_, err := tx.Exec(ctx, `INSERT INTO stock_batches(store_id,product_id,batch_number,quantity_milli) VALUES($1,$2,$3,$4) ON CONFLICT(store_id,product_id,batch_number) DO UPDATE SET quantity_milli=stock_batches.quantity_milli+EXCLUDED.quantity_milli`, storeID, productID, "OPNAME-"+opnameID, diff)
		return err
	}
	remaining := -diff
	rows, err := tx.Query(ctx, `SELECT id,quantity_milli FROM stock_batches WHERE store_id=$1 AND product_id=$2 AND quantity_milli>0 ORDER BY expires_on NULLS LAST,batch_number FOR UPDATE`, storeID, productID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var qty int64
		if err = rows.Scan(&id, &qty); err != nil {
			return err
		}
		take := qty
		if take > remaining {
			take = remaining
		}
		remaining -= take
		if _, err = tx.Exec(ctx, `UPDATE stock_batches SET quantity_milli=quantity_milli-$2 WHERE id=$1`, id, take); err != nil {
			return err
		}
		if remaining == 0 {
			break
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if remaining > 0 {
		return ErrNegativeStock
	}
	return nil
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
		if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT balance_after_milli FROM stock_movements WHERE product_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1),0)::bigint`, v.product).Scan(&current); err != nil {
			return err
		}
		diff := v.physical - current
		if _, err = tx.Exec(ctx, `UPDATE stock_opname_items SET system_quantity_milli=$3,difference_milli=$4 WHERE opname_id=$1 AND product_id=$2`, opnameID, v.product, current, diff); err != nil {
			return err
		}
		if diff == 0 {
			continue
		}
		if err = reconcileOpnameBatchTx(ctx, tx, storeID, v.product, opnameID, diff); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO stock_movements(id,store_id,product_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reference_id,reason,occurred_at,created_by) VALUES($1,$2,$3,NULLIF($4,'')::uuid,'opname',$5,$6,'stock_opname',$7,'Penyesuaian hasil stok opname',now(),$8)`, uuid.NewString(), storeID, v.product, deviceID, diff, v.physical, opnameID, userID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
