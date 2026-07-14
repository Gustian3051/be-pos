package purchase

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

var ErrInvalidPurchase = errors.New("invalid purchase")
var ErrInsufficientStock = errors.New("insufficient stock")

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }
func (r *Repository) Suppliers(ctx context.Context, storeID, q string, limit, offset int) ([]Supplier, error) {
	rows, e := r.db.Query(ctx, `SELECT id,code,name,phone,address,status,version,created_at,updated_at FROM suppliers WHERE store_id=$1 AND ($2='' OR name ILIKE '%'||$2||'%' OR code ILIKE '%'||$2||'%') ORDER BY name LIMIT $3 OFFSET $4`, storeID, q, limit, offset)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Supplier{}
	for rows.Next() {
		var v Supplier
		if e = rows.Scan(&v.ID, &v.Code, &v.Name, &v.Phone, &v.Address, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *Repository) CreateSupplier(ctx context.Context, storeID string, in SupplierInput) (Supplier, error) {
	var v Supplier
	e := r.db.QueryRow(ctx, `INSERT INTO suppliers(store_id,code,name,phone,address) VALUES($1,$2,$3,$4,$5) RETURNING id,code,name,phone,address,status,version,created_at,updated_at`, storeID, in.Code, in.Name, in.Phone, in.Address).Scan(&v.ID, &v.Code, &v.Name, &v.Phone, &v.Address, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt)
	return v, e
}
func (r *Repository) UpdateSupplier(ctx context.Context, storeID, id string, in SupplierInput) (Supplier, error) {
	if in.Status == "" {
		in.Status = "active"
	}
	var v Supplier
	e := r.db.QueryRow(ctx, `UPDATE suppliers SET code=$3,name=$4,phone=$5,address=$6,status=$7 WHERE id=$1 AND store_id=$2 AND version=$8 RETURNING id,code,name,phone,address,status,version,created_at,updated_at`, id, storeID, in.Code, in.Name, in.Phone, in.Address, in.Status, in.Version).Scan(&v.ID, &v.Code, &v.Name, &v.Phone, &v.Address, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt)
	return v, e
}
func (r *Repository) Create(ctx context.Context, storeID, userID string, in CreateInput) (Purchase, error) {
	tx, e := r.db.Begin(ctx)
	if e != nil {
		return Purchase{}, e
	}
	defer tx.Rollback(ctx)
	if in.PurchasedAt.IsZero() {
		in.PurchasedAt = time.Now().UTC()
	}
	var subtotal int64
	for _, item := range in.Items {
		line := item.QuantityMilli*item.UnitCost/1000 - item.Discount
		if line < 0 {
			return Purchase{}, ErrInvalidPurchase
		}
		subtotal += line
	}
	total := subtotal - in.Discount + in.AdditionalCost
	if total < 0 || in.PaidAmount > total || in.PaidAmount > 0 && in.PaymentMethod == "" {
		return Purchase{}, ErrInvalidPurchase
	}
	number := fmt.Sprintf("PUR-%s-%06d", in.PurchasedAt.Format("20060102"), time.Now().UnixNano()%1000000)
	var v Purchase
	e = tx.QueryRow(ctx, `INSERT INTO purchases(store_id,supplier_id,number,invoice_number,subtotal,discount,additional_cost,total,paid_amount,purchased_at,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id,supplier_id,number,invoice_number,subtotal,discount,additional_cost,total,paid_amount,status,purchased_at,received_at,created_at`, storeID, in.SupplierID, number, in.InvoiceNumber, subtotal, in.Discount, in.AdditionalCost, total, in.PaidAmount, in.PurchasedAt, userID).Scan(&v.ID, &v.SupplierID, &v.Number, &v.InvoiceNumber, &v.Subtotal, &v.Discount, &v.AdditionalCost, &v.Total, &v.PaidAmount, &v.Status, &v.PurchasedAt, &v.ReceivedAt, &v.CreatedAt)
	if e != nil {
		return Purchase{}, e
	}
	for _, item := range in.Items {
		var productID string
		var factor int64
		var trackBatch bool
		e = tx.QueryRow(ctx, `SELECT p.id,pu.conversion_factor_milli,p.track_batch FROM product_units pu JOIN products p ON p.id=pu.product_id WHERE pu.id=$1 AND p.store_id=$2`, item.ProductUnitID, storeID).Scan(&productID, &factor, &trackBatch)
		if e != nil {
			return Purchase{}, e
		}
		if trackBatch && item.BatchNumber == "" {
			return Purchase{}, ErrInvalidPurchase
		}
		base := item.QuantityMilli * factor / 1000
		line := item.QuantityMilli*item.UnitCost/1000 - item.Discount
		if _, e = tx.Exec(ctx, `INSERT INTO purchase_items(purchase_id,product_id,product_unit_id,quantity_milli,base_quantity_milli,unit_cost,discount,line_total,batch_number,expires_on) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, v.ID, productID, item.ProductUnitID, item.QuantityMilli, base, item.UnitCost, item.Discount, line, item.BatchNumber, item.ExpiresOn); e != nil {
			return Purchase{}, e
		}
	}
	if in.PaidAmount > 0 {
		if in.PaymentMethod == "cash" && in.ShiftID == nil {
			return Purchase{}, ErrInvalidPurchase
		}
		if _, e = tx.Exec(ctx, `INSERT INTO payments(store_id,purchase_id,shift_id,method,amount,reference,direction,received_by,paid_at) VALUES($1,$2,$3,$4,$5,$6,'out',$7,$8)`, storeID, v.ID, in.ShiftID, in.PaymentMethod, in.PaidAmount, in.PaymentReference, userID, in.PurchasedAt); e != nil {
			return Purchase{}, e
		}
	}
	if e = tx.Commit(ctx); e != nil {
		return Purchase{}, e
	}
	return v, nil
}
func (r *Repository) Receive(ctx context.Context, storeID, userID, deviceID, purchaseID string, dueDate *time.Time) (Purchase, error) {
	tx, e := r.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if e != nil {
		return Purchase{}, e
	}
	defer tx.Rollback(ctx)
	var v Purchase
	e = tx.QueryRow(ctx, `SELECT id,supplier_id,number,invoice_number,subtotal,discount,additional_cost,total,paid_amount,status,purchased_at,received_at,created_at FROM purchases WHERE id=$1 AND store_id=$2 FOR UPDATE`, purchaseID, storeID).Scan(&v.ID, &v.SupplierID, &v.Number, &v.InvoiceNumber, &v.Subtotal, &v.Discount, &v.AdditionalCost, &v.Total, &v.PaidAmount, &v.Status, &v.PurchasedAt, &v.ReceivedAt, &v.CreatedAt)
	if e != nil {
		return Purchase{}, e
	}
	if v.Status != "draft" {
		return Purchase{}, ErrInvalidPurchase
	}
	rows, e := tx.Query(ctx, `SELECT product_id,quantity_milli,base_quantity_milli,line_total,batch_number,expires_on FROM purchase_items WHERE purchase_id=$1 ORDER BY product_id`, purchaseID)
	if e != nil {
		return Purchase{}, e
	}
	type item struct {
		product, batch  string
		qty, base, line int64
		expires         *time.Time
	}
	var items []item
	for rows.Next() {
		var x item
		if e = rows.Scan(&x.product, &x.qty, &x.base, &x.line, &x.batch, &x.expires); e != nil {
			return Purchase{}, e
		}
		items = append(items, x)
	}
	rows.Close()
	for _, x := range items {
		if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, x.product); e != nil {
			return Purchase{}, e
		}
		var current, avg int64
		e = tx.QueryRow(ctx, `SELECT COALESCE(sum(sm.quantity_milli),0)::bigint,COALESCE(pc.average_cost_per_base_milli,0) FROM products p LEFT JOIN stock_movements sm ON sm.product_id=p.id LEFT JOIN product_costs pc ON pc.product_id=p.id WHERE p.id=$1 GROUP BY pc.average_cost_per_base_milli`, x.product).Scan(&current, &avg)
		if e != nil {
			return Purchase{}, e
		}
		newBalance := current + x.base
		newAvg := int64(0)
		if newBalance > 0 {
			newAvg = (current*avg + x.line*1000) / newBalance
		}
		var batchID any
		if x.batch != "" {
			var id string
			if e = tx.QueryRow(ctx, `INSERT INTO stock_batches(store_id,product_id,batch_number,expires_on,quantity_milli) VALUES($1,$2,$3,$4,$5) ON CONFLICT(store_id,product_id,batch_number) DO UPDATE SET quantity_milli=stock_batches.quantity_milli+EXCLUDED.quantity_milli,expires_on=COALESCE(EXCLUDED.expires_on,stock_batches.expires_on) RETURNING id`, storeID, x.product, x.batch, x.expires, x.base).Scan(&id); e != nil {
				return Purchase{}, e
			}
			batchID = id
		}
		if _, e = tx.Exec(ctx, `INSERT INTO stock_movements(id,store_id,product_id,batch_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reference_id,occurred_at,created_by) VALUES($1,$2,$3,$4,NULLIF($5,'')::uuid,'purchase',$6,$7,'purchase',$8,now(),$9)`, uuid.NewString(), storeID, x.product, batchID, deviceID, x.base, newBalance, purchaseID, userID); e != nil {
			return Purchase{}, e
		}
		if _, e = tx.Exec(ctx, `INSERT INTO product_costs(product_id,last_cost_per_base_milli,average_cost_per_base_milli) VALUES($1,$2,$3) ON CONFLICT(product_id) DO UPDATE SET last_cost_per_base_milli=EXCLUDED.last_cost_per_base_milli,average_cost_per_base_milli=EXCLUDED.average_cost_per_base_milli,updated_at=now()`, x.product, x.line*1000/x.base, newAvg); e != nil {
			return Purchase{}, e
		}
		// HPP menu dihitung ulang saat HPP salah satu bahan berubah.
		if _, e = tx.Exec(ctx, `UPDATE product_costs pc SET last_cost_per_base_milli=calc.hpp,average_cost_per_base_milli=calc.hpp,updated_at=now() FROM (
			SELECT pr.product_id,COALESCE(sum(ri.quantity_milli*COALESCE(ic.average_cost_per_base_milli,0)/1000),0)*1000/pr.yield_quantity_milli AS hpp
			FROM product_recipes pr
			JOIN product_recipe_items ri ON ri.recipe_product_id=pr.product_id
			LEFT JOIN product_costs ic ON ic.product_id=ri.ingredient_product_id
			WHERE EXISTS (SELECT 1 FROM product_recipe_items changed WHERE changed.recipe_product_id=pr.product_id AND changed.ingredient_product_id=$1)
			GROUP BY pr.product_id,pr.yield_quantity_milli
		) calc WHERE pc.product_id=calc.product_id`, x.product); e != nil {
			return Purchase{}, e
		}
	}
	balance := v.Total - v.PaidAmount
	if balance > 0 {
		if _, e = tx.Exec(ctx, `INSERT INTO payables(store_id,supplier_id,purchase_id,original_amount,balance,due_date) VALUES($1,$2,$3,$4,$4,$5)`, storeID, v.SupplierID, purchaseID, balance, dueDate); e != nil {
			return Purchase{}, e
		}
	}
	e = tx.QueryRow(ctx, `UPDATE purchases SET status='received',received_at=now() WHERE id=$1 RETURNING status,received_at`, purchaseID).Scan(&v.Status, &v.ReceivedAt)
	if e != nil {
		return Purchase{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return Purchase{}, e
	}
	return v, nil
}
func (r *Repository) List(ctx context.Context, storeID, status string, limit, offset int) ([]Purchase, error) {
	rows, e := r.db.Query(ctx, `SELECT id,supplier_id,number,invoice_number,subtotal,discount,additional_cost,total,paid_amount,status,purchased_at,received_at,created_at FROM purchases WHERE store_id=$1 AND ($2='' OR status=$2) ORDER BY purchased_at DESC LIMIT $3 OFFSET $4`, storeID, status, limit, offset)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Purchase{}
	for rows.Next() {
		var v Purchase
		if e = rows.Scan(&v.ID, &v.SupplierID, &v.Number, &v.InvoiceNumber, &v.Subtotal, &v.Discount, &v.AdditionalCost, &v.Total, &v.PaidAmount, &v.Status, &v.PurchasedAt, &v.ReceivedAt, &v.CreatedAt); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *Repository) PayPayable(ctx context.Context, storeID, userID, id string, in PayInput) error {
	tx, e := r.db.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	var balance int64
	e = tx.QueryRow(ctx, `SELECT balance FROM payables WHERE id=$1 AND store_id=$2 AND status='open' FOR UPDATE`, id, storeID).Scan(&balance)
	if e != nil {
		return e
	}
	if in.Amount > balance {
		return ErrInvalidPurchase
	}
	if in.Method == "cash" && in.ShiftID == nil {
		return ErrInvalidPurchase
	}
	status := "open"
	if balance-in.Amount == 0 {
		status = "paid"
	}
	if _, e = tx.Exec(ctx, `UPDATE payables SET paid_amount=paid_amount+$2,balance=balance-$2,status=$3,updated_at=now() WHERE id=$1`, id, in.Amount, status); e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, `INSERT INTO payments(store_id,payable_id,shift_id,method,amount,reference,direction,received_by) VALUES($1,$2,$3,$4,$5,$6,'out',$7)`, storeID, id, in.ShiftID, in.Method, in.Amount, in.Reference, userID); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
func (r *Repository) Suggestions(ctx context.Context, storeID string) ([]map[string]any, error) {
	rows, e := r.db.Query(ctx, `SELECT p.id product_id,p.sku,p.name,p.primary_supplier_id,s.name supplier_name,p.minimum_stock_milli,COALESCE(sum(sm.quantity_milli),0)::bigint current_stock_milli,GREATEST(p.minimum_stock_milli*2-COALESCE(sum(sm.quantity_milli),0),0)::bigint suggested_base_quantity_milli FROM products p LEFT JOIN suppliers s ON s.id=p.primary_supplier_id LEFT JOIN stock_movements sm ON sm.product_id=p.id WHERE p.store_id=$1 AND p.status='active' GROUP BY p.id,s.name HAVING COALESCE(sum(sm.quantity_milli),0)<=p.minimum_stock_milli ORDER BY suggested_base_quantity_milli DESC`, storeID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []map[string]any{}
	fd := rows.FieldDescriptions()
	for rows.Next() {
		vals, e := rows.Values()
		if e != nil {
			return nil, e
		}
		m := map[string]any{}
		for i, f := range fd {
			m[string(f.Name)] = vals[i]
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
func (r *Repository) Return(ctx context.Context, storeID, userID, deviceID, purchaseID string, in ReturnInput) (string, int64, error) {
	tx, e := r.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if e != nil {
		return "", 0, e
	}
	defer tx.Rollback(ctx)
	var status string
	if e = tx.QueryRow(ctx, `SELECT status FROM purchases WHERE id=$1 AND store_id=$2 FOR UPDATE`, purchaseID, storeID).Scan(&status); e != nil {
		return "", 0, e
	}
	if status != "received" && status != "returned" {
		return "", 0, ErrInvalidPurchase
	}
	returnID := uuid.NewString()
	if _, e = tx.Exec(ctx, `INSERT INTO return_transactions(id,store_id,return_type,source_id,total,reason,created_by,approved_by) VALUES($1,$2,'purchase',$3,0,$4,$5,$5)`, returnID, storeID, purchaseID, in.Reason, userID); e != nil {
		return "", 0, e
	}
	var total int64
	for _, ri := range in.Items {
		var productID string
		var bought, base, line int64
		var batchNumber string
		if e = tx.QueryRow(ctx, `SELECT product_id,quantity_milli,base_quantity_milli,line_total,batch_number FROM purchase_items WHERE id=$1 AND purchase_id=$2`, ri.PurchaseItemID, purchaseID).Scan(&productID, &bought, &base, &line, &batchNumber); e != nil {
			return "", 0, e
		}
		var returned int64
		if e = tx.QueryRow(ctx, `SELECT COALESCE(sum(x.quantity_milli),0)::bigint FROM return_items x JOIN return_transactions rt ON rt.id=x.return_id WHERE rt.source_id=$1 AND x.source_item_id=$2`, purchaseID, ri.PurchaseItemID).Scan(&returned); e != nil {
			return "", 0, e
		}
		if returned+ri.QuantityMilli > bought {
			return "", 0, ErrInvalidPurchase
		}
		baseReturn := ri.QuantityMilli * base / bought
		amount := ri.QuantityMilli * line / bought
		if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, productID); e != nil {
			return "", 0, e
		}
		var balance int64
		if e = tx.QueryRow(ctx, `SELECT COALESCE(sum(quantity_milli),0)::bigint FROM stock_movements WHERE product_id=$1`, productID).Scan(&balance); e != nil {
			return "", 0, e
		}
		if balance < baseReturn {
			return "", 0, ErrInsufficientStock
		}
		total += amount
		if _, e = tx.Exec(ctx, `INSERT INTO return_items(return_id,source_item_id,product_id,quantity_milli,base_quantity_milli,amount) VALUES($1,$2,$3,$4,$5,$6)`, returnID, ri.PurchaseItemID, productID, ri.QuantityMilli, baseReturn, amount); e != nil {
			return "", 0, e
		}
		var batchID any
		if batchNumber != "" {
			var id string
			tag, updateErr := tx.Exec(ctx, `UPDATE stock_batches SET quantity_milli=quantity_milli-$3 WHERE store_id=$1 AND product_id=$2 AND batch_number=$4 AND quantity_milli>=$3`, storeID, productID, baseReturn, batchNumber)
			if updateErr != nil || tag.RowsAffected() != 1 {
				return "", 0, ErrInsufficientStock
			}
			if e = tx.QueryRow(ctx, `SELECT id FROM stock_batches WHERE store_id=$1 AND product_id=$2 AND batch_number=$3`, storeID, productID, batchNumber).Scan(&id); e != nil {
				return "", 0, e
			}
			batchID = id
		}
		if _, e = tx.Exec(ctx, `INSERT INTO stock_movements(id,store_id,product_id,batch_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reference_id,reason,occurred_at,created_by) VALUES($1,$2,$3,$4,NULLIF($5,'')::uuid,'purchase_return',$6,$7,'purchase_return',$8,$9,now(),$10)`, uuid.NewString(), storeID, productID, batchID, deviceID, -baseReturn, balance-baseReturn, returnID, in.Reason, userID); e != nil {
			return "", 0, e
		}
	}
	if in.Settlement == "payable" {
		var id string
		var balance int64
		if e = tx.QueryRow(ctx, `SELECT id,balance FROM payables WHERE purchase_id=$1 AND status='open' FOR UPDATE`, purchaseID).Scan(&id, &balance); e != nil {
			return "", 0, e
		}
		if total > balance {
			return "", 0, ErrInvalidPurchase
		}
		newBalance := balance - total
		newStatus := "open"
		if newBalance == 0 {
			newStatus = "paid"
		}
		if _, e = tx.Exec(ctx, `UPDATE payables SET original_amount=original_amount-$2,balance=$3,status=$4,updated_at=now() WHERE id=$1`, id, total, newBalance, newStatus); e != nil {
			return "", 0, e
		}
	} else {
		if in.Settlement == "cash" && in.ShiftID == nil {
			return "", 0, ErrInvalidPurchase
		}
		if _, e = tx.Exec(ctx, `INSERT INTO payments(store_id,purchase_id,shift_id,method,amount,reference,direction,received_by) VALUES($1,$2,$3,$4,$5,$6,'in',$7)`, storeID, purchaseID, in.ShiftID, in.Settlement, total, "purchase-return:"+returnID, userID); e != nil {
			return "", 0, e
		}
	}
	if _, e = tx.Exec(ctx, `UPDATE return_transactions SET total=$2 WHERE id=$1`, returnID, total); e != nil {
		return "", 0, e
	}
	if _, e = tx.Exec(ctx, `UPDATE purchases SET status='returned' WHERE id=$1`, purchaseID); e != nil {
		return "", 0, e
	}
	if e = tx.Commit(ctx); e != nil {
		return "", 0, e
	}
	return returnID, total, nil
}
