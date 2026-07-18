package purchase

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"math"
	"math/big"
	"strings"
	"time"
)

var ErrInvalidPurchase = errors.New("invalid purchase")
var ErrInsufficientStock = errors.New("insufficient stock")
var ErrSupplierInUse = errors.New("supplier has transaction history")
var ErrShiftRequired = errors.New("cash payment requires active shift")
var ErrInvalidDebt = errors.New("invalid supplier debt")

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }
func purchaseBaseQuantity(q, f int64) (int64, error) {
	if q <= 0 || f <= 0 || q > math.MaxInt64/f {
		return 0, ErrInvalidPurchase
	}
	v := q * f / 1000
	if v <= 0 {
		return 0, ErrInvalidPurchase
	}
	return v, nil
}
func purchaseLineTotal(q, c, d int64) (int64, error) {
	if q <= 0 || c <= 0 || d < 0 || q > math.MaxInt64/c {
		return 0, ErrInvalidPurchase
	}
	v := q * c / 1000
	if d > v {
		return 0, ErrInvalidPurchase
	}
	return v - d, nil
}
func weightedAverageCost(current, average, base, line int64) (int64, error) {
	if base <= 0 || line < 0 || current > math.MaxInt64-base {
		return 0, ErrInvalidPurchase
	}
	balance := current + base
	if balance <= 0 || current <= 0 || average <= 0 {
		return costPerBase(line, base)
	}
	n := new(big.Int).Mul(big.NewInt(current), big.NewInt(average))
	n.Add(n, new(big.Int).Mul(big.NewInt(line), big.NewInt(1000))).Quo(n, big.NewInt(balance))
	if !n.IsInt64() || n.Sign() < 0 {
		return 0, ErrInvalidPurchase
	}
	return n.Int64(), nil
}
func costPerBase(line, base int64) (int64, error) {
	if line < 0 || base <= 0 {
		return 0, ErrInvalidPurchase
	}
	v := new(big.Int).Mul(big.NewInt(line), big.NewInt(1000))
	v.Quo(v, big.NewInt(base))
	if !v.IsInt64() {
		return 0, ErrInvalidPurchase
	}
	return v.Int64(), nil
}
func proportionalAmount(total, weight, sum int64) (int64, error) {
	if total < 0 || weight < 0 || sum <= 0 || weight > sum {
		return 0, ErrInvalidPurchase
	}
	v := new(big.Int).Mul(big.NewInt(total), big.NewInt(weight))
	v.Quo(v, big.NewInt(sum))
	if !v.IsInt64() {
		return 0, ErrInvalidPurchase
	}
	return v.Int64(), nil
}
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
func (r *Repository) DeleteSupplier(ctx context.Context, storeID, id string) error {
	tx, e := r.db.BeginTx(ctx, pgx.TxOptions{})
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	var lockedID string
	if e = tx.QueryRow(ctx, `SELECT id FROM suppliers WHERE id=$1 AND store_id=$2 FOR UPDATE`, id, storeID).Scan(&lockedID); e != nil {
		return e
	}
	var used bool
	if e = tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM purchases WHERE supplier_id=$1
		UNION ALL SELECT 1 FROM products WHERE primary_supplier_id=$1
		UNION ALL SELECT 1 FROM payables WHERE supplier_id=$1
		UNION ALL SELECT 1 FROM supplier_receivables WHERE supplier_id=$1
	)`, id).Scan(&used); e != nil {
		return e
	}
	if used {
		return ErrSupplierInUse
	}
	if _, e = tx.Exec(ctx, `DELETE FROM suppliers WHERE id=$1 AND store_id=$2`, id, storeID); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

func requireOpenShiftTx(ctx context.Context, tx pgx.Tx, storeID, shiftID string) error {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cash_shifts WHERE id=$1 AND store_id=$2 AND status='open')`, shiftID, storeID).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrShiftRequired
	}
	return nil
}

func recomputeDependentMenuCosts(ctx context.Context, tx pgx.Tx, ingredientProductID string) error {
	_, err := tx.Exec(ctx, `UPDATE product_costs pc SET last_cost_per_base_milli=calc.hpp,average_cost_per_base_milli=calc.hpp,updated_at=now() FROM (
		SELECT pr.product_id,COALESCE(sum(ri.quantity_milli*COALESCE(ic.average_cost_per_base_milli,0)/1000),0)*1000/pr.yield_quantity_milli AS hpp
		FROM product_recipes pr
		JOIN product_recipe_items ri ON ri.recipe_product_id=pr.product_id
		LEFT JOIN product_costs ic ON ic.product_id=ri.ingredient_product_id
		WHERE EXISTS (SELECT 1 FROM product_recipe_items changed WHERE changed.recipe_product_id=pr.product_id AND changed.ingredient_product_id=$1)
		GROUP BY pr.product_id,pr.yield_quantity_milli
	) calc WHERE pc.product_id=calc.product_id`, ingredientProductID)
	return err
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
		line, lineErr := purchaseLineTotal(item.QuantityMilli, item.UnitCost, item.Discount)
		if lineErr != nil || subtotal > math.MaxInt64-line {
			return Purchase{}, ErrInvalidPurchase
		}
		subtotal += line
	}
	if in.Discount > subtotal || subtotal-in.Discount > math.MaxInt64-in.AdditionalCost {
		return Purchase{}, ErrInvalidPurchase
	}
	total := subtotal - in.Discount + in.AdditionalCost
	if in.PaidAmount > total || in.PaidAmount > 0 && in.PaymentMethod == "" {
		return Purchase{}, ErrInvalidPurchase
	}
	if in.PaidAmount > 0 && in.PaymentMethod == "cash" {
		if in.ShiftID == nil || *in.ShiftID == "" {
			return Purchase{}, ErrShiftRequired
		}
		if e = requireOpenShiftTx(ctx, tx, storeID, *in.ShiftID); e != nil {
			return Purchase{}, e
		}
	}
	number := fmt.Sprintf("PUR-%s-%06d", in.PurchasedAt.Format("20060102"), time.Now().UnixNano()%1000000)
	var v Purchase
	e = tx.QueryRow(ctx, `INSERT INTO purchases(store_id,supplier_id,number,invoice_number,subtotal,discount,additional_cost,total,paid_amount,due_date,purchased_at,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id,supplier_id,number,invoice_number,subtotal,discount,additional_cost,total,paid_amount,status,purchased_at,received_at,due_date,created_at`, storeID, in.SupplierID, number, in.InvoiceNumber, subtotal, in.Discount, in.AdditionalCost, total, in.PaidAmount, in.DueDate, in.PurchasedAt, userID).Scan(&v.ID, &v.SupplierID, &v.Number, &v.InvoiceNumber, &v.Subtotal, &v.Discount, &v.AdditionalCost, &v.Total, &v.PaidAmount, &v.Status, &v.PurchasedAt, &v.ReceivedAt, &v.DueDate, &v.CreatedAt)
	if e != nil {
		return Purchase{}, e
	}
	for _, item := range in.Items {
		var productID string
		var factor int64
		var trackBatch bool
		e = tx.QueryRow(ctx, `SELECT p.id,pu.conversion_factor_milli,p.track_batch FROM product_units pu JOIN products p ON p.id=pu.product_id WHERE pu.id=$1 AND p.store_id=$2 AND p.status='active' AND p.product_kind NOT IN ('menu','service')`, item.ProductUnitID, storeID).Scan(&productID, &factor, &trackBatch)
		if e != nil {
			return Purchase{}, e
		}
		if trackBatch && item.BatchNumber == "" {
			return Purchase{}, ErrInvalidPurchase
		}
		base, baseErr := purchaseBaseQuantity(item.QuantityMilli, factor)
		line, lineErr := purchaseLineTotal(item.QuantityMilli, item.UnitCost, item.Discount)
		if baseErr != nil || lineErr != nil {
			return Purchase{}, ErrInvalidPurchase
		}
		if _, e = tx.Exec(ctx, `INSERT INTO purchase_items(purchase_id,product_id,product_unit_id,quantity_milli,base_quantity_milli,unit_cost,discount,line_total,batch_number,expires_on) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, v.ID, productID, item.ProductUnitID, item.QuantityMilli, base, item.UnitCost, item.Discount, line, item.BatchNumber, item.ExpiresOn); e != nil {
			return Purchase{}, e
		}
	}
	if in.PaidAmount > 0 {
		if _, e = tx.Exec(ctx, `INSERT INTO payments(store_id,purchase_id,shift_id,method,amount,reference,direction,received_by,paid_at,tendered_amount,change_amount) VALUES($1,$2,$3,$4,$5,$6,'out',$7,$8,$5,0)`, storeID, v.ID, in.ShiftID, in.PaymentMethod, in.PaidAmount, in.PaymentReference, userID, in.PurchasedAt); e != nil {
			return Purchase{}, e
		}
	}
	remainingBalance := total - in.PaidAmount
	if remainingBalance > 0 {
		description := "Sisa pembayaran pembelian " + number
		if _, e = tx.Exec(ctx, `INSERT INTO payables(store_id,supplier_id,purchase_id,original_amount,paid_amount,balance,due_date,source,reference_number,description,created_by) VALUES($1,$2,$3,$4,0,$4,$5,'purchase',$6,$7,$8)`, storeID, in.SupplierID, v.ID, remainingBalance, in.DueDate, strings.TrimSpace(in.InvoiceNumber), description, userID); e != nil {
			return Purchase{}, e
		}
	}
	if e = tx.Commit(ctx); e != nil {
		return Purchase{}, e
	}
	return v, nil
}
func (r *Repository) Receive(ctx context.Context, storeID, userID, deviceID, purchaseID string, in ReceiveInput) (Purchase, error) {
	tx, e := r.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if e != nil {
		return Purchase{}, e
	}
	defer tx.Rollback(ctx)
	var v Purchase
	e = tx.QueryRow(ctx, `SELECT id,supplier_id,number,invoice_number,subtotal,discount,additional_cost,total,paid_amount,status,purchased_at,received_at,due_date,created_at FROM purchases WHERE id=$1 AND store_id=$2 FOR UPDATE`, purchaseID, storeID).Scan(&v.ID, &v.SupplierID, &v.Number, &v.InvoiceNumber, &v.Subtotal, &v.Discount, &v.AdditionalCost, &v.Total, &v.PaidAmount, &v.Status, &v.PurchasedAt, &v.ReceivedAt, &v.DueDate, &v.CreatedAt)
	if e != nil {
		return Purchase{}, e
	}
	if v.Status != "draft" && v.Status != "partially_received" {
		return Purchase{}, ErrInvalidPurchase
	}
	type orderedItem struct {
		id, product, unitID, batch          string
		qty, received, baseTotal, lineTotal int64
		expires                             *time.Time
	}
	rows, e := tx.Query(ctx, `SELECT pi.id,pi.product_id,pi.product_unit_id,pi.quantity_milli,pi.received_quantity_milli,pi.base_quantity_milli,pi.line_total,pi.batch_number,pi.expires_on FROM purchase_items pi JOIN products p ON p.id=pi.product_id WHERE pi.purchase_id=$1 AND p.store_id=$2 ORDER BY p.name,pi.id`, purchaseID, storeID)
	if e != nil {
		return Purchase{}, e
	}
	ordered := map[string]orderedItem{}
	order := []string{}
	for rows.Next() {
		var x orderedItem
		if e = rows.Scan(&x.id, &x.product, &x.unitID, &x.qty, &x.received, &x.baseTotal, &x.lineTotal, &x.batch, &x.expires); e != nil {
			rows.Close()
			return Purchase{}, e
		}
		ordered[x.id] = x
		order = append(order, x.id)
	}
	rows.Close()
	if len(ordered) == 0 {
		return Purchase{}, ErrInvalidPurchase
	}
	requested := map[string]int64{}
	if len(in.Items) == 0 {
		for _, id := range order {
			x := ordered[id]
			if x.qty > x.received {
				requested[id] = x.qty - x.received
			}
		}
	} else {
		for _, item := range in.Items {
			if item.QuantityMilli <= 0 {
				return Purchase{}, ErrInvalidPurchase
			}
			x, ok := ordered[item.PurchaseItemID]
			if !ok || item.QuantityMilli > x.qty-x.received {
				return Purchase{}, ErrInvalidPurchase
			}
			requested[item.PurchaseItemID] += item.QuantityMilli
			if requested[item.PurchaseItemID] > x.qty-x.received {
				return Purchase{}, ErrInvalidPurchase
			}
		}
	}
	type item struct {
		id, product, unitID, batch string
		qty, base, line            int64
		expires                    *time.Time
	}
	items := []item{}
	for _, id := range order {
		receiveQty := requested[id]
		if receiveQty <= 0 {
			continue
		}
		x := ordered[id]
		base, baseErr := proportionalAmount(x.baseTotal, receiveQty, x.qty)
		line, lineErr := proportionalAmount(x.lineTotal, receiveQty, x.qty)
		if baseErr != nil || lineErr != nil || base <= 0 {
			return Purchase{}, ErrInvalidPurchase
		}
		items = append(items, item{id: id, product: x.product, unitID: x.unitID, batch: x.batch, qty: receiveQty, base: base, line: line, expires: x.expires})
	}
	if len(items) == 0 {
		return Purchase{}, ErrInvalidPurchase
	}
	receiptID := uuid.NewString()
	receiveNotes := strings.TrimSpace(in.Notes)
	if _, e = tx.Exec(ctx, `INSERT INTO purchase_receipts(id,store_id,purchase_id,notes,received_by) VALUES($1,$2,$3,$4,$5)`, receiptID, storeID, purchaseID, receiveNotes, userID); e != nil {
		return Purchase{}, e
	}
	totalWeight := int64(0)
	for _, x := range items {
		totalWeight += x.line
	}
	useBase := totalWeight == 0
	if useBase {
		for _, x := range items {
			if totalWeight > math.MaxInt64-x.base {
				return Purchase{}, ErrInvalidPurchase
			}
			totalWeight += x.base
		}
	}
	if totalWeight <= 0 {
		return Purchase{}, ErrInvalidPurchase
	}
	receiveValue := int64(0)
	for _, x := range items {
		receiveValue += x.line
	}
	additionalShare, e := proportionalAmount(v.AdditionalCost, receiveValue, v.Subtotal)
	if e != nil && v.AdditionalCost > 0 {
		return Purchase{}, e
	}
	discountShare, e := proportionalAmount(v.Discount, receiveValue, v.Subtotal)
	if e != nil && v.Discount > 0 {
		return Purchase{}, e
	}
	remainingCost, remainingWeight := receiveValue+additionalShare-discountShare, totalWeight
	if remainingCost < 0 {
		return Purchase{}, ErrInvalidPurchase
	}
	for i := range items {
		weight := items[i].line
		if useBase {
			weight = items[i].base
		}
		allocated := remainingCost
		if i < len(items)-1 {
			allocated, e = proportionalAmount(remainingCost, weight, remainingWeight)
			if e != nil {
				return Purchase{}, e
			}
		}
		items[i].line = allocated
		remainingCost -= allocated
		remainingWeight -= weight
	}
	for _, x := range items {
		if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, x.product); e != nil {
			return Purchase{}, e
		}
		var current, avg int64
		e = tx.QueryRow(ctx, `SELECT COALESCE((SELECT sm.balance_after_milli FROM stock_movements sm WHERE sm.product_id=p.id ORDER BY sm.created_at DESC,sm.id DESC LIMIT 1),0)::bigint,COALESCE(pc.average_cost_per_base_milli,0) FROM products p LEFT JOIN product_costs pc ON pc.product_id=p.id WHERE p.id=$1`, x.product).Scan(&current, &avg)
		if e != nil {
			return Purchase{}, e
		}
		newBalance := current + x.base
		newAvg, averageErr := weightedAverageCost(current, avg, x.base, x.line)
		if averageErr != nil {
			return Purchase{}, averageErr
		}
		lastCost, costErr := costPerBase(x.line, x.base)
		if costErr != nil {
			return Purchase{}, costErr
		}
		var batchID any
		if x.batch != "" {
			var id string
			if e = tx.QueryRow(ctx, `INSERT INTO stock_batches(store_id,product_id,batch_number,expires_on,quantity_milli) VALUES($1,$2,$3,$4,$5) ON CONFLICT(store_id,product_id,batch_number) DO UPDATE SET quantity_milli=stock_batches.quantity_milli+EXCLUDED.quantity_milli,expires_on=COALESCE(EXCLUDED.expires_on,stock_batches.expires_on) RETURNING id`, storeID, x.product, x.batch, x.expires, x.base).Scan(&id); e != nil {
				return Purchase{}, e
			}
			batchID = id
		}
		if _, e = tx.Exec(ctx, `INSERT INTO stock_movements(id,store_id,product_id,product_unit_id,unit_quantity_milli,batch_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reference_id,reason,occurred_at,created_by) VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,'')::uuid,'purchase',$8,$9,'purchase',$10,$11,now(),$12)`, uuid.NewString(), storeID, x.product, x.unitID, x.qty, batchID, deviceID, x.base, newBalance, purchaseID, receiveNotes, userID); e != nil {
			return Purchase{}, e
		}
		updated, updateErr := tx.Exec(ctx, `UPDATE purchase_items SET received_quantity_milli=received_quantity_milli+$2 WHERE id=$1 AND purchase_id=$3 AND received_quantity_milli+$2<=quantity_milli`, x.id, x.qty, purchaseID)
		if updateErr != nil {
			return Purchase{}, updateErr
		}
		if updated.RowsAffected() != 1 {
			return Purchase{}, ErrInvalidPurchase
		}
		if _, e = tx.Exec(ctx, `INSERT INTO purchase_receipt_items(receipt_id,purchase_item_id,product_id,quantity_milli,base_quantity_milli,cost_total) VALUES($1,$2,$3,$4,$5,$6)`, receiptID, x.id, x.product, x.qty, x.base, x.line); e != nil {
			return Purchase{}, e
		}
		if _, e = tx.Exec(ctx, `INSERT INTO product_costs(product_id,last_cost_per_base_milli,average_cost_per_base_milli) VALUES($1,$2,$3) ON CONFLICT(product_id) DO UPDATE SET last_cost_per_base_milli=EXCLUDED.last_cost_per_base_milli,average_cost_per_base_milli=EXCLUDED.average_cost_per_base_milli,updated_at=now()`, x.product, lastCost, newAvg); e != nil {
			return Purchase{}, e
		}
		if e = recomputeDependentMenuCosts(ctx, tx, x.product); e != nil {
			return Purchase{}, e
		}
	}
	var allReceived bool
	if e = tx.QueryRow(ctx, `SELECT COALESCE(bool_and(received_quantity_milli >= quantity_milli),false) FROM purchase_items WHERE purchase_id=$1`, purchaseID).Scan(&allReceived); e != nil {
		return Purchase{}, e
	}
	if allReceived {
		balance := v.Total - v.PaidAmount
		if balance > 0 {
			var exists bool
			if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM payables WHERE purchase_id=$1)`, purchaseID).Scan(&exists); e != nil {
				return Purchase{}, e
			}
			if !exists {
				dueDate := v.DueDate
				if in.DueDate != nil {
					dueDate = in.DueDate
				}
				if _, e = tx.Exec(ctx, `INSERT INTO payables(store_id,supplier_id,purchase_id,original_amount,paid_amount,balance,due_date,source,reference_number,description,created_by) VALUES($1,$2,$3,$4,0,$4,$5,'purchase',$6,$7,$8)`, storeID, v.SupplierID, purchaseID, balance, dueDate, strings.TrimSpace(v.InvoiceNumber), "Sisa pembayaran pembelian "+v.Number, userID); e != nil {
					return Purchase{}, e
				}
			}
		}
		e = tx.QueryRow(ctx, `UPDATE purchases SET status='received',received_at=now() WHERE id=$1 RETURNING status,received_at`, purchaseID).Scan(&v.Status, &v.ReceivedAt)
	} else {
		e = tx.QueryRow(ctx, `UPDATE purchases SET status='partially_received',received_at=NULL WHERE id=$1 RETURNING status,received_at`, purchaseID).Scan(&v.Status, &v.ReceivedAt)
	}
	if e != nil {
		return Purchase{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return Purchase{}, e
	}
	return v, nil
}
func (r *Repository) List(ctx context.Context, storeID, status string, limit, offset int) ([]Purchase, error) {
	rows, e := r.db.Query(ctx, `
		SELECT p.id,p.supplier_id,s.name,p.number,p.invoice_number,p.subtotal,p.discount,p.additional_cost,p.total,p.paid_amount,p.status,p.purchased_at,p.received_at,p.due_date,
		       COALESCE(sum(pi.quantity_milli),0)::bigint AS ordered_quantity_milli,
		       COALESCE(sum(pi.received_quantity_milli),0)::bigint AS received_quantity_milli,
		       COALESCE(last_receipt.notes,'') AS receive_notes,
		       last_receipt.received_at AS last_received_at,
		       p.created_at
		FROM purchases p
		JOIN suppliers s ON s.id=p.supplier_id
		LEFT JOIN purchase_items pi ON pi.purchase_id=p.id
		LEFT JOIN LATERAL (
			SELECT pr.notes,pr.received_at
			FROM purchase_receipts pr
			WHERE pr.purchase_id=p.id
			ORDER BY pr.received_at DESC
			LIMIT 1
		) last_receipt ON true
		WHERE p.store_id=$1 AND ($2='' OR p.status=$2)
		GROUP BY p.id,s.name,last_receipt.notes,last_receipt.received_at
		ORDER BY p.purchased_at DESC
		LIMIT $3 OFFSET $4`, storeID, status, limit, offset)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Purchase{}
	for rows.Next() {
		var v Purchase
		if e = rows.Scan(&v.ID, &v.SupplierID, &v.SupplierName, &v.Number, &v.InvoiceNumber, &v.Subtotal, &v.Discount, &v.AdditionalCost, &v.Total, &v.PaidAmount, &v.Status, &v.PurchasedAt, &v.ReceivedAt, &v.DueDate, &v.OrderedQuantityMilli, &v.ReceivedQuantityMilli, &v.ReceiveNotes, &v.LastReceivedAt, &v.CreatedAt); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *Repository) Get(ctx context.Context, storeID, purchaseID string) (Detail, error) {
	var d Detail
	e := r.db.QueryRow(ctx, `
		SELECT p.id,p.supplier_id,s.name,p.number,p.invoice_number,p.subtotal,p.discount,p.additional_cost,p.total,p.paid_amount,p.status,p.purchased_at,p.received_at,p.due_date,
		       COALESCE(sum(pi.quantity_milli),0)::bigint AS ordered_quantity_milli,
		       COALESCE(sum(pi.received_quantity_milli),0)::bigint AS received_quantity_milli,
		       COALESCE(last_receipt.notes,'') AS receive_notes,
		       last_receipt.received_at AS last_received_at,
		       p.created_at
		FROM purchases p
		JOIN suppliers s ON s.id=p.supplier_id
		LEFT JOIN purchase_items pi ON pi.purchase_id=p.id
		LEFT JOIN LATERAL (
			SELECT pr.notes,pr.received_at
			FROM purchase_receipts pr
			WHERE pr.purchase_id=p.id
			ORDER BY pr.received_at DESC
			LIMIT 1
		) last_receipt ON true
		WHERE p.id=$1 AND p.store_id=$2
		GROUP BY p.id,s.name,last_receipt.notes,last_receipt.received_at`, purchaseID, storeID).Scan(&d.Purchase.ID, &d.Purchase.SupplierID, &d.Purchase.SupplierName, &d.Purchase.Number, &d.Purchase.InvoiceNumber, &d.Purchase.Subtotal, &d.Purchase.Discount, &d.Purchase.AdditionalCost, &d.Purchase.Total, &d.Purchase.PaidAmount, &d.Purchase.Status, &d.Purchase.PurchasedAt, &d.Purchase.ReceivedAt, &d.Purchase.DueDate, &d.Purchase.OrderedQuantityMilli, &d.Purchase.ReceivedQuantityMilli, &d.Purchase.ReceiveNotes, &d.Purchase.LastReceivedAt, &d.Purchase.CreatedAt)
	if e != nil {
		return d, e
	}
	rows, e := r.db.Query(ctx, `SELECT pi.id,pi.purchase_id,pi.product_id,p.name,pi.product_unit_id,u.name,pi.quantity_milli,pi.base_quantity_milli,pi.received_quantity_milli,pi.unit_cost,pi.discount,pi.line_total,pi.batch_number,pi.expires_on FROM purchase_items pi JOIN products p ON p.id=pi.product_id JOIN product_units pu ON pu.id=pi.product_unit_id JOIN units u ON u.id=pu.unit_id WHERE pi.purchase_id=$1 ORDER BY p.name`, purchaseID)
	if e != nil {
		return d, e
	}
	defer rows.Close()
	d.Items = []PurchaseItem{}
	for rows.Next() {
		var item PurchaseItem
		if e = rows.Scan(&item.ID, &item.PurchaseID, &item.ProductID, &item.ProductName, &item.ProductUnitID, &item.UnitName, &item.QuantityMilli, &item.BaseQuantityMilli, &item.ReceivedQuantityMilli, &item.UnitCost, &item.Discount, &item.LineTotal, &item.BatchNumber, &item.ExpiresOn); e != nil {
			return d, e
		}
		d.Items = append(d.Items, item)
	}
	if e = rows.Err(); e != nil {
		return d, e
	}
	d.Receipts = []PurchaseReceipt{}
	receiptRows, e := r.db.Query(ctx, `SELECT pr.id,pr.purchase_id,pr.notes,pr.received_by,u.full_name,pr.received_at FROM purchase_receipts pr JOIN users u ON u.id=pr.received_by WHERE pr.purchase_id=$1 AND pr.store_id=$2 ORDER BY pr.received_at DESC`, purchaseID, storeID)
	if e != nil {
		return d, e
	}
	defer receiptRows.Close()
	receiptIndex := map[string]int{}
	for receiptRows.Next() {
		var receipt PurchaseReceipt
		if e = receiptRows.Scan(&receipt.ID, &receipt.PurchaseID, &receipt.Notes, &receipt.ReceivedBy, &receipt.ReceivedByName, &receipt.ReceivedAt); e != nil {
			return d, e
		}
		receipt.Items = []PurchaseReceiptItem{}
		receiptIndex[receipt.ID] = len(d.Receipts)
		d.Receipts = append(d.Receipts, receipt)
	}
	if e = receiptRows.Err(); e != nil {
		return d, e
	}
	if len(d.Receipts) == 0 {
		return d, nil
	}
	itemRows, e := r.db.Query(ctx, `
		SELECT pri.id,pri.receipt_id,pri.purchase_item_id,pri.product_id,p.name,u.name,pri.quantity_milli,pri.base_quantity_milli,pri.cost_total
		FROM purchase_receipt_items pri
		JOIN purchase_items pi ON pi.id=pri.purchase_item_id
		JOIN products p ON p.id=pri.product_id
		JOIN product_units pu ON pu.id=pi.product_unit_id
		JOIN units u ON u.id=pu.unit_id
		WHERE pri.receipt_id IN (SELECT id FROM purchase_receipts WHERE purchase_id=$1 AND store_id=$2)
		ORDER BY p.name`, purchaseID, storeID)
	if e != nil {
		return d, e
	}
	defer itemRows.Close()
	for itemRows.Next() {
		var item PurchaseReceiptItem
		if e = itemRows.Scan(&item.ID, &item.ReceiptID, &item.PurchaseItemID, &item.ProductID, &item.ProductName, &item.UnitName, &item.QuantityMilli, &item.BaseQuantityMilli, &item.CostTotal); e != nil {
			return d, e
		}
		if index, ok := receiptIndex[item.ReceiptID]; ok {
			d.Receipts[index].Items = append(d.Receipts[index].Items, item)
		}
	}
	return d, itemRows.Err()
}

func (r *Repository) PayPayable(ctx context.Context, storeID, userID, id string, in PayInput) error {
	tx, e := r.db.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	var balance int64
	var purchaseID *string
	e = tx.QueryRow(ctx, `SELECT balance,purchase_id FROM payables WHERE id=$1 AND store_id=$2 AND status='open' FOR UPDATE`, id, storeID).Scan(&balance, &purchaseID)
	if errors.Is(e, pgx.ErrNoRows) {
		return ErrInvalidDebt
	}
	if e != nil {
		return e
	}
	if in.Amount <= 0 || in.Amount > balance {
		return ErrInvalidDebt
	}
	status := "open"
	if balance-in.Amount == 0 {
		status = "paid"
	}
	if in.Method == "cash" {
		if in.ShiftID == nil || *in.ShiftID == "" {
			return ErrShiftRequired
		}
		if e = requireOpenShiftTx(ctx, tx, storeID, *in.ShiftID); e != nil {
			return e
		}
	}
	if _, e = tx.Exec(ctx, `UPDATE payables SET paid_amount=paid_amount+$2,balance=balance-$2,status=$3,updated_at=now() WHERE id=$1`, id, in.Amount, status); e != nil {
		return e
	}
	if purchaseID != nil {
		if _, e = tx.Exec(ctx, `UPDATE purchases SET paid_amount=LEAST(total,paid_amount+$2) WHERE id=$1 AND store_id=$3`, *purchaseID, in.Amount, storeID); e != nil {
			return e
		}
	}
	if _, e = tx.Exec(ctx, `INSERT INTO payments(store_id,payable_id,shift_id,method,amount,reference,direction,received_by,tendered_amount,change_amount) VALUES($1,$2,$3,$4,$5,$6,'out',$7,$5,0)`, storeID, id, in.ShiftID, in.Method, in.Amount, in.Reference, userID); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

func (r *Repository) Payables(ctx context.Context, storeID, status, query string, overdue bool, limit, offset int) ([]Payable, error) {
	rows, err := r.db.Query(ctx, `
		SELECT p.id,p.supplier_id,s.name,p.purchase_id,COALESCE(pu.number,''),p.original_amount,p.paid_amount,p.balance,p.due_date,p.status,p.source,p.reference_number,p.description,p.created_at,p.updated_at
		FROM payables p
		JOIN suppliers s ON s.id=p.supplier_id
		LEFT JOIN purchases pu ON pu.id=p.purchase_id
		WHERE p.store_id=$1
		  AND ($2='' OR p.status=$2)
		  AND (NOT $3 OR (p.status='open' AND p.due_date<CURRENT_DATE))
		  AND ($4='' OR s.name ILIKE '%'||$4||'%' OR p.reference_number ILIKE '%'||$4||'%' OR p.description ILIKE '%'||$4||'%' OR pu.number ILIKE '%'||$4||'%')
		ORDER BY CASE WHEN p.status='open' THEN 0 ELSE 1 END,p.due_date NULLS LAST,p.created_at DESC
		LIMIT $5 OFFSET $6`, storeID, status, overdue, strings.TrimSpace(query), limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Payable{}
	for rows.Next() {
		var value Payable
		if err = rows.Scan(&value.ID, &value.SupplierID, &value.SupplierName, &value.PurchaseID, &value.PurchaseNumber, &value.OriginalAmount, &value.PaidAmount, &value.Balance, &value.DueDate, &value.Status, &value.Source, &value.ReferenceNumber, &value.Description, &value.CreatedAt, &value.UpdatedAt); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *Repository) CreateManualPayable(ctx context.Context, storeID, userID string, input ManualDebtInput) (Payable, error) {
	input.Description = strings.TrimSpace(input.Description)
	input.ReferenceNumber = strings.TrimSpace(input.ReferenceNumber)
	var value Payable
	err := r.db.QueryRow(ctx, `WITH inserted AS (
		INSERT INTO payables(store_id,supplier_id,purchase_id,original_amount,paid_amount,balance,due_date,status,source,reference_number,description,created_by)
		SELECT $1,s.id,NULL,$3,0,$3,$4,'open','manual',$5,$6,$7
		FROM suppliers s WHERE s.id=$2 AND s.store_id=$1 AND s.status='active'
		RETURNING id,supplier_id,purchase_id,original_amount,paid_amount,balance,due_date,status,source,reference_number,description,created_at,updated_at
	) SELECT i.id,i.supplier_id,s.name,i.purchase_id,''::text,i.original_amount,i.paid_amount,i.balance,i.due_date,i.status,i.source,i.reference_number,i.description,i.created_at,i.updated_at
	FROM inserted i JOIN suppliers s ON s.id=i.supplier_id`, storeID, input.SupplierID, input.Amount, input.DueDate, input.ReferenceNumber, input.Description, userID).Scan(
		&value.ID, &value.SupplierID, &value.SupplierName, &value.PurchaseID, &value.PurchaseNumber,
		&value.OriginalAmount, &value.PaidAmount, &value.Balance, &value.DueDate, &value.Status,
		&value.Source, &value.ReferenceNumber, &value.Description, &value.CreatedAt, &value.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Payable{}, ErrInvalidDebt
	}
	return value, err
}

func (r *Repository) SupplierReceivables(ctx context.Context, storeID, status, query string, overdue bool, limit, offset int) ([]SupplierReceivable, error) {
	rows, err := r.db.Query(ctx, `
		SELECT sr.id,sr.supplier_id,s.name,sr.original_amount,sr.paid_amount,sr.balance,sr.due_date,sr.status,sr.reference_number,sr.description,sr.created_at,sr.updated_at
		FROM supplier_receivables sr
		JOIN suppliers s ON s.id=sr.supplier_id
		WHERE sr.store_id=$1
		  AND ($2='' OR sr.status=$2)
		  AND (NOT $3 OR (sr.status='open' AND sr.due_date<CURRENT_DATE))
		  AND ($4='' OR s.name ILIKE '%'||$4||'%' OR sr.reference_number ILIKE '%'||$4||'%' OR sr.description ILIKE '%'||$4||'%')
		ORDER BY CASE WHEN sr.status='open' THEN 0 ELSE 1 END,sr.due_date NULLS LAST,sr.created_at DESC
		LIMIT $5 OFFSET $6`, storeID, status, overdue, strings.TrimSpace(query), limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []SupplierReceivable{}
	for rows.Next() {
		var value SupplierReceivable
		if err = rows.Scan(&value.ID, &value.SupplierID, &value.SupplierName, &value.OriginalAmount, &value.PaidAmount, &value.Balance, &value.DueDate, &value.Status, &value.ReferenceNumber, &value.Description, &value.CreatedAt, &value.UpdatedAt); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *Repository) CreateSupplierReceivable(ctx context.Context, storeID, userID string, input ManualDebtInput) (SupplierReceivable, error) {
	input.Description = strings.TrimSpace(input.Description)
	input.ReferenceNumber = strings.TrimSpace(input.ReferenceNumber)
	var value SupplierReceivable
	err := r.db.QueryRow(ctx, `WITH inserted AS (
		INSERT INTO supplier_receivables(store_id,supplier_id,original_amount,paid_amount,balance,due_date,status,reference_number,description,created_by)
		SELECT $1,s.id,$3,0,$3,$4,'open',$5,$6,$7
		FROM suppliers s WHERE s.id=$2 AND s.store_id=$1 AND s.status='active'
		RETURNING id,supplier_id,original_amount,paid_amount,balance,due_date,status,reference_number,description,created_at,updated_at
	) SELECT i.id,i.supplier_id,s.name,i.original_amount,i.paid_amount,i.balance,i.due_date,i.status,i.reference_number,i.description,i.created_at,i.updated_at
	FROM inserted i JOIN suppliers s ON s.id=i.supplier_id`, storeID, input.SupplierID, input.Amount, input.DueDate, input.ReferenceNumber, input.Description, userID).Scan(
		&value.ID, &value.SupplierID, &value.SupplierName, &value.OriginalAmount, &value.PaidAmount,
		&value.Balance, &value.DueDate, &value.Status, &value.ReferenceNumber, &value.Description,
		&value.CreatedAt, &value.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return SupplierReceivable{}, ErrInvalidDebt
	}
	return value, err
}

func (r *Repository) PaySupplierReceivable(ctx context.Context, storeID, userID, id string, input PayInput) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var balance int64
	if err = tx.QueryRow(ctx, `SELECT balance FROM supplier_receivables WHERE id=$1 AND store_id=$2 AND status='open' FOR UPDATE`, id, storeID).Scan(&balance); errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidDebt
	} else if err != nil {
		return err
	}
	if input.Amount <= 0 || input.Amount > balance {
		return ErrInvalidDebt
	}
	if input.Method == "cash" {
		if input.ShiftID == nil || *input.ShiftID == "" {
			return ErrShiftRequired
		}
		if err = requireOpenShiftTx(ctx, tx, storeID, *input.ShiftID); err != nil {
			return err
		}
	}
	status := "open"
	if input.Amount == balance {
		status = "paid"
	}
	if _, err = tx.Exec(ctx, `UPDATE supplier_receivables SET paid_amount=paid_amount+$2,balance=balance-$2,status=$3,updated_at=now() WHERE id=$1`, id, input.Amount, status); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO payments(store_id,supplier_receivable_id,shift_id,method,amount,reference,direction,received_by,tendered_amount,change_amount) VALUES($1,$2,$3,$4,$5,$6,'in',$7,$5,0)`, storeID, id, input.ShiftID, input.Method, input.Amount, strings.TrimSpace(input.Reference), userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *Repository) DebtPayments(ctx context.Context, storeID, debtID string, receivable bool) ([]DebtPayment, error) {
	column := "payable_id"
	if receivable {
		column = "supplier_receivable_id"
	}
	rows, err := r.db.Query(ctx, `SELECT id,method,amount,reference,direction,paid_at,created_at FROM payments WHERE store_id=$1 AND `+column+`=$2 ORDER BY paid_at DESC,created_at DESC,id`, storeID, debtID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []DebtPayment{}
	for rows.Next() {
		var value DebtPayment
		if err = rows.Scan(&value.ID, &value.Method, &value.Amount, &value.Reference, &value.Direction, &value.PaidAt, &value.CreatedAt); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *Repository) DebtSummary(ctx context.Context, storeID string) (map[string]int64, error) {
	var payableOpen, payableOverdue, receivableOpen, receivableOverdue int64
	err := r.db.QueryRow(ctx, `SELECT
		COALESCE((SELECT sum(balance) FROM payables WHERE store_id=$1 AND status='open'),0)::bigint,
		COALESCE((SELECT sum(balance) FROM payables WHERE store_id=$1 AND status='open' AND due_date<CURRENT_DATE),0)::bigint,
		COALESCE((SELECT sum(balance) FROM supplier_receivables WHERE store_id=$1 AND status='open'),0)::bigint,
		COALESCE((SELECT sum(balance) FROM supplier_receivables WHERE store_id=$1 AND status='open' AND due_date<CURRENT_DATE),0)::bigint`, storeID).Scan(&payableOpen, &payableOverdue, &receivableOpen, &receivableOverdue)
	if err != nil {
		return nil, err
	}
	return map[string]int64{
		"payable_open": payableOpen, "payable_overdue": payableOverdue,
		"receivable_open": receivableOpen, "receivable_overdue": receivableOverdue,
	}, nil
}

func (r *Repository) Suggestions(ctx context.Context, storeID string, limit, offset int) ([]map[string]any, error) {
	rows, e := r.db.Query(ctx, `SELECT p.id product_id,p.sku,p.name,p.primary_supplier_id,s.name supplier_name,p.minimum_stock_milli,COALESCE(balance.balance_after_milli,0)::bigint current_stock_milli,GREATEST(p.minimum_stock_milli*2-COALESCE(balance.balance_after_milli,0),0)::bigint suggested_base_quantity_milli FROM products p LEFT JOIN suppliers s ON s.id=p.primary_supplier_id LEFT JOIN LATERAL (SELECT sm.balance_after_milli FROM stock_movements sm WHERE sm.product_id=p.id ORDER BY sm.created_at DESC,sm.id DESC LIMIT 1) balance ON true WHERE p.store_id=$1 AND p.status='active' AND p.product_kind NOT IN ('menu','service') AND COALESCE(balance.balance_after_milli,0)<=p.minimum_stock_milli ORDER BY suggested_base_quantity_milli DESC,p.name LIMIT $2 OFFSET $3`, storeID, limit, offset)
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
		if e = tx.QueryRow(ctx, `SELECT COALESCE((SELECT balance_after_milli FROM stock_movements WHERE product_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1),0)::bigint`, productID).Scan(&balance); e != nil {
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
		var avg int64
		if e = tx.QueryRow(ctx, `SELECT COALESCE(average_cost_per_base_milli,0) FROM product_costs WHERE product_id=$1`, productID).Scan(&avg); e != nil && !errors.Is(e, pgx.ErrNoRows) {
			return "", 0, e
		}
		newAvg := int64(0)
		if balance-baseReturn > 0 {
			valueBefore := balance * avg / 1000
			valueAfter := valueBefore - amount
			if valueAfter < 0 {
				valueAfter = 0
			}
			newAvg = valueAfter * 1000 / (balance - baseReturn)
		}
		if _, e = tx.Exec(ctx, `INSERT INTO product_costs(product_id,last_cost_per_base_milli,average_cost_per_base_milli) VALUES($1,$2,$2) ON CONFLICT(product_id) DO UPDATE SET average_cost_per_base_milli=$2,updated_at=now()`, productID, newAvg); e != nil {
			return "", 0, e
		}
		if e = recomputeDependentMenuCosts(ctx, tx, productID); e != nil {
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
		if in.Settlement == "cash" {
			if in.ShiftID == nil || *in.ShiftID == "" {
				return "", 0, ErrShiftRequired
			}
			if e = requireOpenShiftTx(ctx, tx, storeID, *in.ShiftID); e != nil {
				return "", 0, e
			}
		}
		if _, e = tx.Exec(ctx, `INSERT INTO payments(store_id,purchase_id,shift_id,method,amount,reference,direction,received_by,tendered_amount,change_amount) VALUES($1,$2,$3,$4,$5,$6,'in',$7,$5,0)`, storeID, purchaseID, in.ShiftID, in.Settlement, total, "purchase-return:"+returnID, userID); e != nil {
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
