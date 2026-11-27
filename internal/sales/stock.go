package sales

import (
	"context"
	"errors"
	"math/big"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var ErrBatchExpired = errors.New("only expired batches remain")

// netItemsSQL membagi total penjualan (sesudah diskon transaksi dan
// pembulatan) ke baris secara kumulatif sehingga jumlahnya tepat sama.
const netItemsSQL = `SELECT si.id,
	(COALESCE(floor(s.total::numeric*sum(si.line_total) OVER w/NULLIF(sum(si.line_total) OVER (),0)),0)
	 -COALESCE(floor(s.total::numeric*(sum(si.line_total) OVER w-si.line_total)/NULLIF(sum(si.line_total) OVER (),0)),0))::bigint AS net
	FROM sale_items si JOIN sales s ON s.id=si.sale_id WHERE si.sale_id=$1
	WINDOW w AS (ORDER BY si.id)`

// mulDiv menghitung value*part/whole tanpa melimpah.
func mulDiv(value, part, whole int64) int64 {
	result := new(big.Int).Mul(big.NewInt(value), big.NewInt(part))
	return result.Quo(result, big.NewInt(whole)).Int64()
}

type stockContext struct {
	storeID, userID, deviceID string
	allowNegative             bool
	// expiryAt menentukan batch mana yang sudah kedaluwarsa.
	expiryAt time.Time
}

func latestBalanceTx(ctx context.Context, tx pgx.Tx, productID string) (int64, error) {
	var balance int64
	err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT balance_after_milli FROM stock_movements WHERE product_id=$1 ORDER BY seq DESC LIMIT 1),0)::bigint`, productID).Scan(&balance)
	return balance, err
}

// consumeStockTx mengurangi stok untuk penjualan. Batch yang paling cepat
// kedaluwarsa dipakai lebih dulu; batch yang sudah lewat tanggal tidak dijual.
func consumeStockTx(ctx context.Context, tx pgx.Tx, s stockContext, saleID, productID string, quantity int64, trackBatch bool, soldAt time.Time) error {
	balance, err := latestBalanceTx(ctx, tx, productID)
	if err != nil {
		return err
	}
	if balance-quantity < 0 && !s.allowNegative {
		return ErrInsufficientStock
	}
	movement := func(batchID any, take int64) error {
		balance -= take
		_, err := tx.Exec(ctx, `INSERT INTO stock_movements(id,store_id,product_id,batch_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reference_id,occurred_at,created_by) VALUES($1,$2,$3,$4,NULLIF($5,'')::uuid,'sale',$6,$7,'sale',$8,$9,$10)`, uuid.NewString(), s.storeID, productID, batchID, s.deviceID, -take, balance, saleID, soldAt, s.userID)
		return err
	}
	if !trackBatch {
		return movement(nil, quantity)
	}

	rows, err := tx.Query(ctx, `SELECT b.id,b.quantity_milli,COALESCE(b.expires_on<($2::timestamptz AT TIME ZONE st.timezone)::date,false)
		FROM stock_batches b JOIN stores st ON st.id=b.store_id
		WHERE b.product_id=$1 AND b.quantity_milli>0 ORDER BY b.expires_on NULLS LAST,b.batch_number FOR UPDATE OF b`, productID, s.expiryAt)
	if err != nil {
		return err
	}
	type batch struct {
		id       string
		quantity int64
	}
	var usable []batch
	expiredLeft := false
	for rows.Next() {
		var b batch
		var expired bool
		if err = rows.Scan(&b.id, &b.quantity, &expired); err != nil {
			rows.Close()
			return err
		}
		if expired {
			expiredLeft = true
			continue
		}
		usable = append(usable, b)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}

	remaining := quantity
	for _, b := range usable {
		take := min(b.quantity, remaining)
		if take == 0 {
			break
		}
		if _, err = tx.Exec(ctx, `UPDATE stock_batches SET quantity_milli=quantity_milli-$2 WHERE id=$1`, b.id, take); err != nil {
			return err
		}
		if err = movement(b.id, take); err != nil {
			return err
		}
		remaining -= take
	}
	switch {
	case remaining == 0:
		return nil
	case expiredLeft:
		return ErrBatchExpired
	case !s.allowNegative:
		return ErrInsufficientStock
	}
	return movement(nil, remaining)
}

// restoreStockTx mengembalikan stok retur atau void ke batch asal penjualan.
func restoreStockTx(ctx context.Context, tx pgx.Tx, s stockContext, saleID, returnID, referenceType, productID string, quantity int64, trackBatch bool, reason string) error {
	balance, err := latestBalanceTx(ctx, tx, productID)
	if err != nil {
		return err
	}
	movement := func(batchID any, put int64) error {
		balance += put
		_, err := tx.Exec(ctx, `INSERT INTO stock_movements(id,store_id,product_id,batch_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reference_id,reason,occurred_at,created_by) VALUES($1,$2,$3,$4,NULLIF($5,'')::uuid,'sale_return',$6,$7,$8,$9,$10,now(),$11)`, uuid.NewString(), s.storeID, productID, batchID, s.deviceID, put, balance, referenceType, returnID, reason, s.userID)
		return err
	}
	if !trackBatch {
		return movement(nil, quantity)
	}

	// Sisa yang belum dikembalikan per batch; batch NULL berasal dari stok minus
	// dan dilunasi lebih dulu.
	rows, err := tx.Query(ctx, `SELECT m.batch_id,(-sum(m.quantity_milli))::bigint
		FROM stock_movements m LEFT JOIN stock_batches b ON b.id=m.batch_id
		WHERE m.product_id=$1 AND (m.reference_type='sale' AND m.reference_id=$2
			OR m.reference_type IN ('sale_return','sale_void') AND m.reference_id IN (SELECT id FROM return_transactions WHERE return_type='sale' AND source_id=$2))
		GROUP BY m.batch_id,b.expires_on,b.batch_number HAVING sum(m.quantity_milli)<0
		ORDER BY (m.batch_id IS NOT NULL),b.expires_on DESC NULLS FIRST,b.batch_number DESC`, productID, saleID)
	if err != nil {
		return err
	}
	type outstanding struct {
		batchID  *string
		quantity int64
	}
	var sources []outstanding
	for rows.Next() {
		var o outstanding
		if err = rows.Scan(&o.batchID, &o.quantity); err != nil {
			rows.Close()
			return err
		}
		sources = append(sources, o)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}

	remaining := quantity
	for _, source := range sources {
		put := min(source.quantity, remaining)
		if put == 0 {
			break
		}
		if source.batchID != nil {
			if _, err = tx.Exec(ctx, `UPDATE stock_batches SET quantity_milli=quantity_milli+$2 WHERE id=$1`, *source.batchID, put); err != nil {
				return err
			}
		}
		if err = movement(source.batchID, put); err != nil {
			return err
		}
		remaining -= put
	}
	if remaining == 0 {
		return nil
	}
	// Penjualan lama tanpa jejak batch.
	var batchID string
	if err = tx.QueryRow(ctx, `INSERT INTO stock_batches(store_id,product_id,batch_number,quantity_milli) VALUES($1,$2,$3,$4) ON CONFLICT(store_id,product_id,batch_number) DO UPDATE SET quantity_milli=stock_batches.quantity_milli+EXCLUDED.quantity_milli RETURNING id`, s.storeID, productID, "RETURN-"+returnID, remaining).Scan(&batchID); err != nil {
		return err
	}
	return movement(batchID, remaining)
}
