package purchase

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pos/backend/internal/platform/database"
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
var ErrVersionConflict = errors.New("version conflict")
var ErrOrderState = errors.New("purchase order cannot change from its current state")
var ErrInvalidReference = errors.New("supplier or shift does not belong to this store")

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
	rows, e := r.db.Query(ctx, `SELECT id,code,name,phone,address,status,version,created_at,updated_at FROM suppliers WHERE store_id=$1 AND ($2='' OR name ILIKE '%'||$2||'%' OR code ILIKE '%'||$2||'%') ORDER BY name,id LIMIT $3 OFFSET $4`, storeID, q, limit, offset)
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
	var v Supplier
	// Status kosong mempertahankan status lama.
	e := r.db.QueryRow(ctx, `UPDATE suppliers SET code=$3,name=$4,phone=$5,address=$6,status=COALESCE(NULLIF($7,''),status) WHERE id=$1 AND store_id=$2 AND version=$8 RETURNING id,code,name,phone,address,status,version,created_at,updated_at`, id, storeID, in.Code, in.Name, in.Phone, in.Address, in.Status, in.Version).Scan(&v.ID, &v.Code, &v.Name, &v.Phone, &v.Address, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt)
	if errors.Is(e, pgx.ErrNoRows) {
		var exists bool
		if err := r.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM suppliers WHERE id=$1 AND store_id=$2)`, id, storeID).Scan(&exists); err != nil {
			return v, err
		}
		if exists {
			return v, ErrVersionConflict
		}
	}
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

// requireOpenShiftTx mengunci sif terbuka milik perangkat yang membayar.
func requireOpenShiftTx(ctx context.Context, tx pgx.Tx, storeID, deviceID, shiftID string) error {
	var id string
	err := tx.QueryRow(ctx, `SELECT id FROM cash_shifts WHERE id=$1 AND store_id=$2 AND device_id=NULLIF($3,'')::uuid AND status='open' FOR SHARE`, shiftID, storeID, deviceID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrShiftRequired
	}
	return err
}

// requireOwnShiftTx memastikan sif opsional (pembayaran non-tunai) milik toko.
func requireOwnShiftTx(ctx context.Context, tx pgx.Tx, storeID string, shiftID *string) error {
	if shiftID == nil {
		return nil
	}
	owned, err := database.ShiftInStore(ctx, tx, storeID, "", *shiftID)
	if err == nil && !owned {
		return ErrInvalidReference
	}
	return err
}

func recomputeDependentMenuCosts(ctx context.Context, tx pgx.Tx, ingredientProductID string) error {
	_, err := tx.Exec(ctx, `UPDATE product_costs pc SET last_cost_per_base_milli=calc.hpp,average_cost_per_base_milli=calc.hpp,updated_at=now() FROM (
		SELECT pr.product_id,div(COALESCE(sum(ri.quantity_milli::numeric*COALESCE(NULLIF(ic.average_cost_per_base_milli,0),ic.last_cost_per_base_milli,0)),0),pr.yield_quantity_milli::numeric)::bigint AS hpp
		FROM product_recipes pr
		JOIN product_recipe_items ri ON ri.recipe_product_id=pr.product_id
		LEFT JOIN product_costs ic ON ic.product_id=ri.ingredient_product_id
		WHERE EXISTS (SELECT 1 FROM product_recipe_items changed WHERE changed.recipe_product_id=pr.product_id AND changed.ingredient_product_id=$1)
		GROUP BY pr.product_id,pr.yield_quantity_milli
	) calc WHERE pc.product_id=calc.product_id`, ingredientProductID)
	return err
}

func (r *Repository) Create(ctx context.Context, storeID, userID, deviceID string, in CreateInput) (Purchase, error) {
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
		if e = requireOpenShiftTx(ctx, tx, storeID, deviceID, *in.ShiftID); e != nil {
			return Purchase{}, e
		}
	}
	var supplierOK bool
	if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM suppliers WHERE id::text=lower($1) AND store_id=$2 AND status='active')`, in.SupplierID, storeID).Scan(&supplierOK); e != nil {
		return Purchase{}, e
	}
	if !supplierOK {
		return Purchase{}, ErrInvalidReference
	}
	in.ShiftID = database.OptionalID(in.ShiftID)
	if e = requireOwnShiftTx(ctx, tx, storeID, in.ShiftID); e != nil {
		return Purchase{}, e
	}
	number := fmt.Sprintf("PUR-%s-%.8s", in.PurchasedAt.Format("20060102"), strings.ReplaceAll(uuid.NewString(), "-", ""))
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
		if item.QuantityMilli%1000 != 0 {
			var allows bool
			if e = tx.QueryRow(ctx, `SELECT u.allows_fraction FROM product_units pu JOIN units u ON u.id=pu.unit_id WHERE pu.id=$1`, item.ProductUnitID).Scan(&allows); e != nil {
				return Purchase{}, e
			}
			if !allows {
				return Purchase{}, ErrInvalidPurchase
			}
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
		if _, e = tx.Exec(ctx, `INSERT INTO payments(store_id,purchase_id,shift_id,method,amount,reference,direction,received_by,tendered_amount,change_amount) VALUES($1,$2,$3,$4,$5,$6,'out',$7,$5,0)`, storeID, v.ID, in.ShiftID, in.PaymentMethod, in.PaidAmount, in.PaymentReference, userID); e != nil {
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
func (r *Repository) Receive(ctx context.Context, storeID, userID, deviceID, purchaseID string, in ReceiveInput) (v Purchase, err error) {
	err = database.RetrySerializable(ctx, func() error {
		var attemptErr error
		v, attemptErr = r.receiveOnce(ctx, storeID, userID, deviceID, purchaseID, in)
		return attemptErr
	})
	return v, err
}

func (r *Repository) receiveOnce(ctx context.Context, storeID, userID, deviceID, purchaseID string, in ReceiveInput) (Purchase, error) {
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
	if rowsErr := rows.Err(); rowsErr != nil {
		return Purchase{}, rowsErr
	}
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
		// Kumulatif: penerimaan terakhir mengambil sisa pembulatan.
		share := func(total int64) (int64, error) {
			after, err := proportionalAmount(total, x.received+receiveQty, x.qty)
			if err != nil {
				return 0, err
			}
			before, err := proportionalAmount(total, x.received, x.qty)
			return after - before, err
		}
		base, baseErr := share(x.baseTotal)
		line, lineErr := share(x.lineTotal)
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
	// Biaya tambahan dan diskon dibagi menurut nilai; bila seluruh barang
	// gratis, menurut jumlah.
	var before, now, whole int64
	for _, id := range order {
		x := ordered[id]
		total := x.lineTotal
		if v.Subtotal == 0 {
			total = x.baseTotal
		}
		done, doneErr := proportionalAmount(total, x.received, x.qty)
		after, afterErr := proportionalAmount(total, x.received+requested[id], x.qty)
		if doneErr != nil || afterErr != nil {
			return Purchase{}, ErrInvalidPurchase
		}
		before, now, whole = before+done, now+after-done, whole+total
	}
	headerShare := func(value int64) (int64, error) {
		after, err := proportionalAmount(value, before+now, whole)
		if err != nil {
			return 0, err
		}
		done, err := proportionalAmount(value, before, whole)
		return after - done, err
	}
	additionalShare, e := headerShare(v.AdditionalCost)
	if e != nil {
		return Purchase{}, e
	}
	discountShare, e := headerShare(v.Discount)
	if e != nil {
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
		if i < len(items)-1 && remainingWeight <= 0 {
			allocated = 0
		} else if i < len(items)-1 {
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
		e = tx.QueryRow(ctx, `SELECT COALESCE((SELECT sm.balance_after_milli FROM stock_movements sm WHERE sm.product_id=p.id ORDER BY sm.seq DESC LIMIT 1),0)::bigint,COALESCE(pc.average_cost_per_base_milli,0) FROM products p LEFT JOIN product_costs pc ON pc.product_id=p.id WHERE p.id=$1`, x.product).Scan(&current, &avg)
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
			if e = tx.QueryRow(ctx, `INSERT INTO stock_batches(store_id,product_id,batch_number,expires_on,quantity_milli) VALUES($1,$2,$3,$4,$5) ON CONFLICT(store_id,product_id,batch_number) DO UPDATE SET quantity_milli=stock_batches.quantity_milli+EXCLUDED.quantity_milli,expires_on=LEAST(stock_batches.expires_on,EXCLUDED.expires_on) RETURNING id`, storeID, x.product, x.batch, x.expires, x.base).Scan(&id); e != nil {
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
	if in.DueDate != nil {
		if _, e = tx.Exec(ctx, `UPDATE purchases SET due_date=$2 WHERE id=$1`, purchaseID, in.DueDate); e != nil {
			return Purchase{}, e
		}
		if _, e = tx.Exec(ctx, `UPDATE payables SET due_date=$2,updated_at=now() WHERE purchase_id=$1`, purchaseID, in.DueDate); e != nil {
			return Purchase{}, e
		}
		v.DueDate = in.DueDate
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

func (r *Repository) PayPayable(ctx context.Context, storeID, userID, deviceID, id string, in PayInput) error {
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
	in.ShiftID = database.OptionalID(in.ShiftID)
	if e = requireOwnShiftTx(ctx, tx, storeID, in.ShiftID); e != nil {
		return e
	}
	if in.Method == "cash" {
		if in.ShiftID == nil || *in.ShiftID == "" {
			return ErrShiftRequired
		}
		if e = requireOpenShiftTx(ctx, tx, storeID, deviceID, *in.ShiftID); e != nil {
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
		  AND (NOT $3 OR (p.status='open' AND p.due_date<(now() AT TIME ZONE (SELECT timezone FROM stores WHERE id=$1))::date))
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
		  AND (NOT $3 OR (sr.status='open' AND sr.due_date<(now() AT TIME ZONE (SELECT timezone FROM stores WHERE id=$1))::date))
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

func (r *Repository) PaySupplierReceivable(ctx context.Context, storeID, userID, deviceID, id string, input PayInput) error {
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
	input.ShiftID = database.OptionalID(input.ShiftID)
	if err = requireOwnShiftTx(ctx, tx, storeID, input.ShiftID); err != nil {
		return err
	}
	if input.Method == "cash" {
		if input.ShiftID == nil || *input.ShiftID == "" {
			return ErrShiftRequired
		}
		if err = requireOpenShiftTx(ctx, tx, storeID, deviceID, *input.ShiftID); err != nil {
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
		COALESCE((SELECT sum(balance) FROM payables WHERE store_id=$1 AND status='open' AND due_date<(now() AT TIME ZONE (SELECT timezone FROM stores WHERE id=$1))::date),0)::bigint,
		COALESCE((SELECT sum(balance) FROM supplier_receivables WHERE store_id=$1 AND status='open'),0)::bigint,
		COALESCE((SELECT sum(balance) FROM supplier_receivables WHERE store_id=$1 AND status='open' AND due_date<(now() AT TIME ZONE (SELECT timezone FROM stores WHERE id=$1))::date),0)::bigint`, storeID).Scan(&payableOpen, &payableOverdue, &receivableOpen, &receivableOverdue)
	if err != nil {
		return nil, err
	}
	return map[string]int64{
		"payable_open": payableOpen, "payable_overdue": payableOverdue,
		"receivable_open": receivableOpen, "receivable_overdue": receivableOverdue,
	}, nil
}

func (r *Repository) Suggestions(ctx context.Context, storeID string, limit, offset int) ([]map[string]any, error) {
	rows, e := r.db.Query(ctx, `SELECT p.id::text product_id,p.sku,p.name,p.primary_supplier_id::text primary_supplier_id,s.name supplier_name,p.minimum_stock_milli,COALESCE(balance.balance_after_milli,0)::bigint current_stock_milli,GREATEST(p.minimum_stock_milli*2-COALESCE(balance.balance_after_milli,0),0)::bigint suggested_base_quantity_milli FROM products p LEFT JOIN suppliers s ON s.id=p.primary_supplier_id LEFT JOIN LATERAL (SELECT sm.balance_after_milli FROM stock_movements sm WHERE sm.product_id=p.id ORDER BY sm.seq DESC LIMIT 1) balance ON true WHERE p.store_id=$1 AND p.status='active' AND p.product_kind NOT IN ('menu','service') AND COALESCE(balance.balance_after_milli,0)<=p.minimum_stock_milli ORDER BY suggested_base_quantity_milli DESC,p.name LIMIT $2 OFFSET $3`, storeID, limit, offset)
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
func (r *Repository) Return(ctx context.Context, storeID, userID, deviceID, purchaseID string, in ReturnInput) (id string, total int64, err error) {
	err = database.RetrySerializable(ctx, func() error {
		var attemptErr error
		id, total, attemptErr = r.returnOnce(ctx, storeID, userID, deviceID, purchaseID, in)
		return attemptErr
	})
	return id, total, err
}

func (r *Repository) returnOnce(ctx context.Context, storeID, userID, deviceID, purchaseID string, in ReturnInput) (string, int64, error) {
	tx, e := r.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if e != nil {
		return "", 0, e
	}
	defer tx.Rollback(ctx)
	var status string
	if e = tx.QueryRow(ctx, `SELECT status FROM purchases WHERE id=$1 AND store_id=$2 FOR UPDATE`, purchaseID, storeID).Scan(&status); e != nil {
		return "", 0, e
	}
	if status != "received" && status != "returned" && status != "partially_received" {
		return "", 0, ErrInvalidPurchase
	}
	returnID := uuid.NewString()
	if _, e = tx.Exec(ctx, `INSERT INTO return_transactions(id,store_id,return_type,source_id,total,reason,created_by,approved_by) VALUES($1,$2,'purchase',$3,0,$4,$5,$5)`, returnID, storeID, purchaseID, in.Reason, userID); e != nil {
		return "", 0, e
	}
	// landed adalah nilai persediaan yang keluar (termasuk diskon header dan
	// biaya tambahan saat diterima); total adalah uang yang kembali dari
	// pemasok (neto diskon header, tanpa biaya tambahan).
	shiftID := database.OptionalID(in.ShiftID)
	if e = requireOwnShiftTx(ctx, tx, storeID, shiftID); e != nil {
		return "", 0, e
	}
	var total int64
	for _, ri := range in.Items {
		var productID string
		var bought, base, line, received int64
		var batchNumber string
		if e = tx.QueryRow(ctx, `SELECT product_id,quantity_milli,base_quantity_milli,line_total,batch_number,received_quantity_milli FROM purchase_items WHERE id=$1 AND purchase_id=$2`, ri.PurchaseItemID, purchaseID).Scan(&productID, &bought, &base, &line, &batchNumber, &received); e != nil {
			return "", 0, e
		}
		var returned int64
		if e = tx.QueryRow(ctx, `SELECT COALESCE(sum(x.quantity_milli),0)::bigint FROM return_items x JOIN return_transactions rt ON rt.id=x.return_id WHERE rt.source_id=$1 AND x.source_item_id=$2`, purchaseID, ri.PurchaseItemID).Scan(&returned); e != nil {
			return "", 0, e
		}
		if returned > received || ri.QuantityMilli > received-returned {
			return "", 0, ErrInvalidPurchase
		}
		// Diskon header dibagi per baris secara kumulatif agar jumlahnya pas.
		var netLine, receivedCost int64
		if e = tx.QueryRow(ctx, `SELECT x.net,COALESCE((SELECT sum(cost_total) FROM purchase_receipt_items WHERE purchase_item_id=$2),x.line)::bigint
			FROM (SELECT pi.id,pi.line_total AS line,
				(pi.line_total
				 - COALESCE(floor(p.discount::numeric*sum(pi.line_total) OVER w/NULLIF(p.subtotal,0)),0)
				 + COALESCE(floor(p.discount::numeric*(sum(pi.line_total) OVER w-pi.line_total)/NULLIF(p.subtotal,0)),0))::bigint AS net
				FROM purchase_items pi JOIN purchases p ON p.id=pi.purchase_id WHERE pi.purchase_id=$1
				WINDOW w AS (ORDER BY pi.id)) x WHERE x.id=$2`, purchaseID, ri.PurchaseItemID).Scan(&netLine, &receivedCost); e != nil {
			return "", 0, e
		}
		// share menghitung bagian retur ini secara kumulatif sehingga retur
		// terakhir mengambil sisa pembulatan.
		share := func(value int64) (int64, error) {
			after, err := proportionalAmount(value, returned+ri.QuantityMilli, bought)
			if err != nil {
				return 0, err
			}
			before, err := proportionalAmount(value, returned, bought)
			return after - before, err
		}
		baseReturn, e := share(base)
		if e != nil || baseReturn <= 0 {
			return "", 0, ErrInvalidPurchase
		}
		amount, e := share(netLine)
		if e != nil {
			return "", 0, e
		}
		afterCost, e := proportionalAmount(receivedCost, returned+ri.QuantityMilli, received)
		if e != nil {
			return "", 0, e
		}
		beforeCost, e := proportionalAmount(receivedCost, returned, received)
		if e != nil {
			return "", 0, e
		}
		cost := afterCost - beforeCost
		if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, productID); e != nil {
			return "", 0, e
		}
		var balance int64
		if e = tx.QueryRow(ctx, `SELECT COALESCE((SELECT balance_after_milli FROM stock_movements WHERE product_id=$1 ORDER BY seq DESC LIMIT 1),0)::bigint`, productID).Scan(&balance); e != nil {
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
			if updateErr != nil {
				return "", 0, updateErr
			}
			if tag.RowsAffected() != 1 {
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
		// Stok habis: HPP terakhir dipertahankan.
		newAvg := avg
		if balance-baseReturn > 0 {
			valueBefore := balance * avg / 1000
			valueAfter := valueBefore - cost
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
	// Retur mengurangi hutang yang masih terbuka lebih dulu; hanya sisanya,
	// sebatas uang yang sudah dibayar, yang dicatat sebagai uang masuk.
	var payableID, payableStatus string
	var balance, instalments int64
	e = tx.QueryRow(ctx, `SELECT id,status,balance,paid_amount FROM payables WHERE purchase_id=$1 FOR UPDATE`, purchaseID).Scan(&payableID, &payableStatus, &balance, &instalments)
	if e != nil && !errors.Is(e, pgx.ErrNoRows) {
		return "", 0, e
	}
	var credit int64
	if payableStatus == "open" {
		credit = min(total, balance)
	}
	refund := total - credit
	if in.Settlement == "payable" && (payableStatus != "open" || refund > 0) {
		return "", 0, ErrInvalidPurchase
	}
	if credit > 0 {
		newStatus := "open"
		if balance == credit {
			newStatus = "paid"
		}
		if _, e = tx.Exec(ctx, `UPDATE payables SET balance=balance-$2,status=$3,updated_at=now() WHERE id=$1`, payableID, credit, newStatus); e != nil {
			return "", 0, e
		}
	}
	if refund > 0 {
		var paid int64
		if e = tx.QueryRow(ctx, `SELECT COALESCE(sum(CASE WHEN direction='out' THEN amount ELSE -amount END),0)::bigint FROM payments WHERE purchase_id=$1`, purchaseID).Scan(&paid); e != nil {
			return "", 0, e
		}
		if refund > paid+instalments {
			return "", 0, ErrInvalidPurchase
		}
		if in.Settlement == "cash" {
			if shiftID == nil {
				return "", 0, ErrShiftRequired
			}
			if e = requireOpenShiftTx(ctx, tx, storeID, deviceID, *shiftID); e != nil {
				return "", 0, e
			}
		}
		if _, e = tx.Exec(ctx, `INSERT INTO payments(store_id,purchase_id,shift_id,method,amount,reference,direction,received_by,tendered_amount,change_amount) VALUES($1,$2,$3,$4,$5,$6,'in',$7,$5,0)`, storeID, purchaseID, shiftID, in.Settlement, refund, "purchase-return:"+returnID, userID); e != nil {
			return "", 0, e
		}
	}
	if _, e = tx.Exec(ctx, `UPDATE return_transactions SET total=$2 WHERE id=$1`, returnID, total); e != nil {
		return "", 0, e
	}
	if _, e = tx.Exec(ctx, `UPDATE purchases SET status='returned' WHERE id=$1 AND status<>'partially_received' AND NOT EXISTS(
		SELECT 1 FROM purchase_items pi WHERE pi.purchase_id=$1 AND pi.received_quantity_milli>COALESCE((SELECT sum(ri.quantity_milli) FROM return_items ri JOIN return_transactions rt ON rt.id=ri.return_id WHERE rt.source_id=$1 AND ri.source_item_id=pi.id),0))`, purchaseID); e != nil {
		return "", 0, e
	}
	if e = tx.Commit(ctx); e != nil {
		return "", 0, e
	}
	return returnID, total, nil
}

// ReturnRefund mengembalikan uang yang diterima untuk satu retur pembelian.
func (r *Repository) ReturnRefund(ctx context.Context, storeID, returnID string) (int64, error) {
	var amount int64
	err := r.db.QueryRow(ctx, `SELECT COALESCE(sum(amount),0)::bigint FROM payments WHERE store_id=$1 AND direction='in' AND reference='purchase-return:'||$2`, storeID, returnID).Scan(&amount)
	return amount, err
}

// Cancel membatalkan pesanan yang belum menerima barang maupun pembayaran.
func (r *Repository) Cancel(ctx context.Context, storeID, purchaseID string) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var status string
	var paid int64
	if err = tx.QueryRow(ctx, `SELECT status,paid_amount FROM purchases WHERE id=$1 AND store_id=$2 FOR UPDATE`, purchaseID, storeID).Scan(&status, &paid); err != nil {
		return err
	}
	if status != "draft" || paid > 0 {
		return ErrOrderState
	}
	if _, err = tx.Exec(ctx, `UPDATE payables SET balance=0,status='cancelled',updated_at=now() WHERE purchase_id=$1`, purchaseID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE purchases SET status='cancelled' WHERE id=$1`, purchaseID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Close menutup pesanan yang barangnya hanya datang sebagian: hutang dan total
// dikurangi nilai yang tidak diterima.
func (r *Repository) Close(ctx context.Context, storeID, purchaseID string) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var status, supplierID, number, createdBy string
	var total int64
	if err = tx.QueryRow(ctx, `SELECT status,total,supplier_id,number,created_by FROM purchases WHERE id=$1 AND store_id=$2 FOR UPDATE`, purchaseID, storeID).Scan(&status, &total, &supplierID, &number, &createdBy); err != nil {
		return err
	}
	if status != "partially_received" {
		return ErrOrderState
	}
	var received int64
	if err = tx.QueryRow(ctx, `SELECT COALESCE(sum(ri.cost_total),0)::bigint FROM purchase_receipt_items ri JOIN purchase_receipts r ON r.id=ri.receipt_id WHERE r.purchase_id=$1`, purchaseID).Scan(&received); err != nil {
		return err
	}
	if unreceived := total - received; unreceived > 0 {
		var balance int64
		err = tx.QueryRow(ctx, `SELECT balance FROM payables WHERE purchase_id=$1 AND status='open' FOR UPDATE`, purchaseID).Scan(&balance)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		reduction := min(balance, unreceived)
		if reduction > 0 {
			if _, err = tx.Exec(ctx, `UPDATE payables SET balance=balance-$2,status=CASE WHEN balance=$2 THEN 'paid' ELSE status END,updated_at=now() WHERE purchase_id=$1`, purchaseID, reduction); err != nil {
				return err
			}
		}
		// Yang sudah dibayar untuk barang yang tidak datang menjadi tagihan ke pemasok.
		if excess := unreceived - reduction; excess > 0 {
			if _, err = tx.Exec(ctx, `INSERT INTO supplier_receivables(store_id,supplier_id,original_amount,paid_amount,balance,status,reference_number,description,created_by) VALUES($1,$2,$3,0,$3,'open',$4,$5,$6)`, storeID, supplierID, excess, number, "Kelebihan bayar pembelian "+number+" yang ditutup", createdBy); err != nil {
				return err
			}
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE purchases SET total=$2,paid_amount=LEAST(paid_amount,$2),status='received',received_at=now() WHERE id=$1`, purchaseID, received); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RecomputeDependentMenuCosts menghitung ulang HPP menu yang memakai bahan ini.
func RecomputeDependentMenuCosts(ctx context.Context, tx pgx.Tx, ingredientProductID string) error {
	return recomputeDependentMenuCosts(ctx, tx, ingredientProductID)
}
