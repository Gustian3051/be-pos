package sales

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

type pricedItem struct {
	input                            ItemInput
	productID, productName, unitName string
	factor, price, base, line, cost  int64
	trackBatch                       bool
	allowsFraction                   bool
	productKind                      string
}

func (r *Repository) Create(ctx context.Context, storeID, userID, deviceID string, in CreateInput) (Detail, bool, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return Detail{}, false, err
	}
	defer tx.Rollback(ctx)
	var existing string
	err = tx.QueryRow(ctx, `SELECT id FROM sales WHERE id=$1`, in.ID).Scan(&existing)
	if err == nil {
		detail, e := getDetailTx(ctx, tx, storeID, in.ID)
		return detail, true, e
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Detail{}, false, err
	}
	if in.BusinessAt.IsZero() {
		in.BusinessAt = time.Now().UTC()
	}
	if len(in.Items) == 0 || len(in.Payments) == 0 {
		return Detail{}, false, ErrInvalidSale
	}
	var allowNegative, requireDebtApproval bool
	var discountThreshold int
	var debtThreshold int64
	if err = tx.QueryRow(ctx, `SELECT allow_negative_stock,require_debt_approval,discount_approval_threshold_bps,debt_approval_threshold FROM stores WHERE id=$1`, storeID).Scan(&allowNegative, &requireDebtApproval, &discountThreshold, &debtThreshold); err != nil {
		return Detail{}, false, err
	}
	var priced []pricedItem
	var subtotal, itemDiscount, costTotal int64
	for _, item := range in.Items {
		var p pricedItem
		p.input = item
		err = tx.QueryRow(ctx, `SELECT p.id,p.name,u.name,pu.conversion_factor_milli,COALESCE((SELECT pr.price FROM price_rules pr WHERE pr.product_unit_id=pu.id AND pr.minimum_quantity_milli<=$3 AND pr.effective_from<=now() AND (pr.effective_until IS NULL OR pr.effective_until>now()) ORDER BY pr.minimum_quantity_milli DESC,pr.effective_from DESC LIMIT 1),NULLIF(CASE COALESCE(NULLIF($4,''),'general') WHEN 'reseller' THEN pu.sale_price_reseller WHEN 'agent' THEN pu.sale_price_agent ELSE pu.sale_price_general END,0),NULLIF(pu.sale_price_general,0),pu.sale_price),COALESCE(NULLIF(pc.average_cost_per_base_milli,0),pc.last_cost_per_base_milli,0),p.track_batch,u.allows_fraction,p.product_kind FROM product_units pu JOIN products p ON p.id=pu.product_id JOIN units u ON u.id=pu.unit_id LEFT JOIN product_costs pc ON pc.product_id=p.id WHERE pu.id=$1 AND p.store_id=$2 AND p.status='active'`, item.ProductUnitID, storeID, item.QuantityMilli, item.PriceTier).Scan(&p.productID, &p.productName, &p.unitName, &p.factor, &p.price, &p.cost, &p.trackBatch, &p.allowsFraction, &p.productKind)
		if err != nil {
			return Detail{}, false, err
		}
		if !p.allowsFraction && item.QuantityMilli%1000 != 0 {
			return Detail{}, false, ErrInvalidSale
		}
		if item.PriceTier != "" && item.PriceTier != "general" && !in.Approved {
			return Detail{}, false, ErrApprovalRequired
		}
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, p.productID); err != nil {
			return Detail{}, false, err
		}
		p.base, err = CalculateBaseQuantity(item.QuantityMilli, p.factor)
		if err != nil {
			return Detail{}, false, err
		}
		p.line, err = CalculateLine(item.QuantityMilli, p.price, item.Discount)
		if err != nil {
			return Detail{}, false, err
		}
		if p.productKind == "menu" {
			valid, validationErr := validateRecipeStock(ctx, tx, p.productID, p.base, allowNegative)
			if validationErr != nil {
				return Detail{}, false, validationErr
			}
			if !valid {
				return Detail{}, false, ErrInvalidSale
			}
		} else if p.productKind != "service" {
			var balance int64
			if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT balance_after_milli FROM stock_movements WHERE product_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1),0)::bigint`, p.productID).Scan(&balance); err != nil {
				return Detail{}, false, err
			}
			if balance-p.base < 0 && !allowNegative {
				return Detail{}, false, ErrInsufficientStock
			}
		}
		p.cost = p.base * p.cost / 1000
		subtotal += p.line + item.Discount
		itemDiscount += item.Discount
		costTotal += p.cost
		priced = append(priced, p)
	}
	total := subtotal - itemDiscount - in.TransactionDiscount + in.Rounding
	if total < 0 {
		return Detail{}, false, ErrInvalidSale
	}
	if SumPayments(in.Payments) != total {
		return Detail{}, false, ErrPaymentMismatch
	}
	for i := range in.Payments {
		payment := &in.Payments[i]
		if payment.TenderedAmount == 0 {
			payment.TenderedAmount = payment.Amount
		}
		if payment.Method == "cash" {
			if in.ShiftID == nil || *in.ShiftID == "" {
				return Detail{}, false, ErrShiftRequired
			}
			if err = requireOpenShiftTx(ctx, tx, storeID, deviceID, *in.ShiftID); err != nil {
				return Detail{}, false, err
			}
			if payment.TenderedAmount < payment.Amount {
				return Detail{}, false, ErrPaymentMismatch
			}
			payment.ChangeAmount = payment.TenderedAmount - payment.Amount
		} else {
			payment.TenderedAmount = payment.Amount
			payment.ChangeAmount = 0
		}
	}
	if !in.Approved && subtotal > 0 && (itemDiscount+in.TransactionDiscount)*10000/subtotal > int64(discountThreshold) {
		return Detail{}, false, ErrApprovalRequired
	}
	var debtAmount int64
	for _, p := range in.Payments {
		if p.Method == "debt" {
			debtAmount += p.Amount
		}
	}
	if debtAmount > 0 {
		if in.CustomerID == nil {
			return Detail{}, false, ErrInvalidSale
		}
		var blocked bool
		var limit, balance int64
		if err = tx.QueryRow(ctx, `SELECT c.blocked,c.credit_limit,COALESCE(sum(r.balance) FILTER(WHERE r.status='open'),0)::bigint FROM customers c LEFT JOIN receivables r ON r.customer_id=c.id WHERE c.id=$1 AND c.store_id=$2 GROUP BY c.id`, *in.CustomerID, storeID).Scan(&blocked, &limit, &balance); err != nil {
			return Detail{}, false, err
		}
		if blocked || !in.Approved && (limit > 0 && balance+debtAmount > limit || requireDebtApproval && debtAmount > debtThreshold) {
			return Detail{}, false, ErrApprovalRequired
		}
	}
	number := fmt.Sprintf("POS-%s-%06d", time.Now().In(time.FixedZone("WIB", 7*3600)).Format("20060102"), in.DeviceSequence)
	_, err = tx.Exec(ctx, `INSERT INTO sales(id,store_id,device_id,shift_id,cashier_id,customer_id,number,device_sequence,subtotal,item_discount,transaction_discount,rounding,total,cost_total,notes,business_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`, in.ID, storeID, deviceID, in.ShiftID, userID, in.CustomerID, number, in.DeviceSequence, subtotal, itemDiscount, in.TransactionDiscount, in.Rounding, total, costTotal, in.Notes, in.BusinessAt)
	if err != nil {
		return Detail{}, false, err
	}
	for _, p := range priced {
		var itemID string
		err = tx.QueryRow(ctx, `INSERT INTO sale_items(sale_id,product_id,product_unit_id,product_name,unit_name,quantity_milli,base_quantity_milli,unit_price,discount,line_total,cost_total) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id`, in.ID, p.productID, p.input.ProductUnitID, p.productName, p.unitName, p.input.QuantityMilli, p.base, p.price, p.input.Discount, p.line, p.cost).Scan(&itemID)
		if err != nil {
			return Detail{}, false, err
		}
		if p.productKind == "service" {
			continue
		}
		if p.productKind == "menu" {
			consumed, consumeErr := consumeRecipeStock(ctx, tx, storeID, userID, deviceID, in.ID, p.productID, p.base, allowNegative, in.BusinessAt)
			if consumeErr != nil {
				return Detail{}, false, consumeErr
			}
			if !consumed {
				return Detail{}, false, ErrInvalidSale
			}
			continue
		}
		var current int64
		if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT balance_after_milli FROM stock_movements WHERE product_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1),0)::bigint`, p.productID).Scan(&current); err != nil {
			return Detail{}, false, err
		}
		if current-p.base < 0 && !allowNegative {
			return Detail{}, false, ErrInsufficientStock
		}
		if p.trackBatch {
			remaining := p.base
			rows, queryErr := tx.Query(ctx, `SELECT id,quantity_milli FROM stock_batches WHERE product_id=$1 AND quantity_milli>0 ORDER BY expires_on NULLS LAST,batch_number FOR UPDATE`, p.productID)
			if queryErr != nil {
				return Detail{}, false, queryErr
			}
			type batch struct {
				id  string
				qty int64
			}
			var batches []batch
			for rows.Next() {
				var b batch
				if scanErr := rows.Scan(&b.id, &b.qty); scanErr != nil {
					rows.Close()
					return Detail{}, false, scanErr
				}
				batches = append(batches, b)
			}
			rows.Close()
			running := current
			for _, b := range batches {
				if remaining == 0 {
					break
				}
				take := b.qty
				if take > remaining {
					take = remaining
				}
				remaining -= take
				running -= take
				if _, err = tx.Exec(ctx, `UPDATE stock_batches SET quantity_milli=quantity_milli-$2 WHERE id=$1`, b.id, take); err != nil {
					return Detail{}, false, err
				}
				if _, err = tx.Exec(ctx, `INSERT INTO stock_movements(id,store_id,product_id,batch_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reference_id,occurred_at,created_by) VALUES($1,$2,$3,$4,$5,'sale',$6,$7,'sale',$8,$9,$10)`, uuid.NewString(), storeID, p.productID, b.id, deviceID, -take, running, in.ID, in.BusinessAt, userID); err != nil {
					return Detail{}, false, err
				}
			}
			if remaining > 0 {
				return Detail{}, false, ErrInsufficientStock
			}
		} else {
			if _, err = tx.Exec(ctx, `INSERT INTO stock_movements(id,store_id,product_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reference_id,occurred_at,created_by) VALUES($1,$2,$3,$4,'sale',$5,$6,'sale',$7,$8,$9)`, uuid.NewString(), storeID, p.productID, deviceID, -p.base, current-p.base, in.ID, in.BusinessAt, userID); err != nil {
				return Detail{}, false, err
			}
		}
	}
	for _, p := range in.Payments {
		if _, err = tx.Exec(ctx, `INSERT INTO payments(store_id,sale_id,shift_id,method,amount,reference,direction,received_by,paid_at,tendered_amount,change_amount) VALUES($1,$2,$3,$4,$5,$6,'in',$7,$8,$9,$10)`, storeID, in.ID, in.ShiftID, p.Method, p.Amount, p.Reference, userID, in.BusinessAt, p.TenderedAmount, p.ChangeAmount); err != nil {
			return Detail{}, false, err
		}
	}
	if debtAmount > 0 {
		due := in.DueDate
		if _, err = tx.Exec(ctx, `INSERT INTO receivables(store_id,customer_id,sale_id,original_amount,balance,due_date) VALUES($1,$2,$3,$4,$4,$5)`, storeID, *in.CustomerID, in.ID, debtAmount, due); err != nil {
			return Detail{}, false, err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE devices SET last_sequence=GREATEST(last_sequence,$2),last_sync_at=now() WHERE id=$1 AND store_id=$3`, deviceID, in.DeviceSequence, storeID); err != nil {
		return Detail{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Detail{}, false, err
	}
	detail, err := r.Get(ctx, storeID, in.ID)
	return detail, false, err
}

func validateRecipeStock(ctx context.Context, tx pgx.Tx, menuProductID string, soldBaseMilli int64, allowNegative bool) (bool, error) {
	rows, err := tx.Query(ctx, `SELECT ri.ingredient_product_id,(ri.quantity_milli*$2+pr.yield_quantity_milli-1)/pr.yield_quantity_milli FROM product_recipes pr JOIN product_recipe_items ri ON ri.recipe_product_id=pr.product_id WHERE pr.product_id=$1 ORDER BY ri.ingredient_product_id`, menuProductID, soldBaseMilli)
	if err != nil {
		return false, err
	}
	type requirement struct {
		ingredientID string
		required     int64
	}
	requirements := []requirement{}
	for rows.Next() {
		var v requirement
		if err = rows.Scan(&v.ingredientID, &v.required); err != nil {
			rows.Close()
			return false, err
		}
		requirements = append(requirements, v)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return false, err
	}
	rows.Close()
	for _, v := range requirements {
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, v.ingredientID); err != nil {
			return false, err
		}
		var balance int64
		if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT balance_after_milli FROM stock_movements WHERE product_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1),0)::bigint`, v.ingredientID).Scan(&balance); err != nil {
			return false, err
		}
		if balance-v.required < 0 && !allowNegative {
			return false, ErrInsufficientStock
		}
	}
	return len(requirements) > 0, nil
}

func consumeRecipeStock(ctx context.Context, tx pgx.Tx, storeID, userID, deviceID, saleID, menuProductID string, soldBaseMilli int64, allowNegative bool, businessAt time.Time) (bool, error) {
	rows, err := tx.Query(ctx, `SELECT ri.ingredient_product_id,(ri.quantity_milli*$2+pr.yield_quantity_milli-1)/pr.yield_quantity_milli FROM product_recipes pr JOIN product_recipe_items ri ON ri.recipe_product_id=pr.product_id WHERE pr.product_id=$1 ORDER BY ri.ingredient_product_id`, menuProductID, soldBaseMilli)
	if err != nil {
		return false, err
	}
	type recipeConsumption struct {
		productID string
		quantity  int64
	}
	var consumptions []recipeConsumption
	for rows.Next() {
		var value recipeConsumption
		if err = rows.Scan(&value.productID, &value.quantity); err != nil {
			rows.Close()
			return false, err
		}
		consumptions = append(consumptions, value)
	}
	rows.Close()
	if len(consumptions) == 0 {
		return false, nil
	}
	for _, value := range consumptions {
		if err = consumeRecipeIngredient(ctx, tx, storeID, userID, deviceID, saleID, value.productID, value.quantity, allowNegative, businessAt); err != nil {
			return false, err
		}
	}
	return true, nil
}

func consumeRecipeIngredient(ctx context.Context, tx pgx.Tx, storeID, userID, deviceID, saleID, productID string, quantity int64, allowNegative bool, businessAt time.Time) error {
	var current int64
	var trackBatch bool
	if err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT sm.balance_after_milli FROM stock_movements sm WHERE sm.product_id=p.id ORDER BY sm.created_at DESC,sm.id DESC LIMIT 1),0)::bigint,p.track_batch FROM products p WHERE p.id=$1 AND p.store_id=$2`, productID, storeID).Scan(&current, &trackBatch); err != nil {
		return err
	}
	if current-quantity < 0 && !allowNegative {
		return ErrInsufficientStock
	}
	if !trackBatch {
		_, err := tx.Exec(ctx, `INSERT INTO stock_movements(id,store_id,product_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reference_id,occurred_at,created_by) VALUES($1,$2,$3,$4,'sale',$5,$6,'sale',$7,$8,$9)`, uuid.NewString(), storeID, productID, deviceID, -quantity, current-quantity, saleID, businessAt, userID)
		return err
	}
	remaining := quantity
	rows, err := tx.Query(ctx, `SELECT id,quantity_milli FROM stock_batches WHERE product_id=$1 AND quantity_milli>0 ORDER BY expires_on NULLS LAST,batch_number FOR UPDATE`, productID)
	if err != nil {
		return err
	}
	type batch struct {
		id  string
		qty int64
	}
	var batches []batch
	for rows.Next() {
		var value batch
		if err = rows.Scan(&value.id, &value.qty); err != nil {
			rows.Close()
			return err
		}
		batches = append(batches, value)
	}
	rows.Close()
	running := current
	for _, value := range batches {
		if remaining == 0 {
			break
		}
		take := value.qty
		if take > remaining {
			take = remaining
		}
		remaining -= take
		running -= take
		if _, err = tx.Exec(ctx, `UPDATE stock_batches SET quantity_milli=quantity_milli-$2 WHERE id=$1`, value.id, take); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO stock_movements(id,store_id,product_id,batch_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reference_id,occurred_at,created_by) VALUES($1,$2,$3,$4,$5,'sale',$6,$7,'sale',$8,$9,$10)`, uuid.NewString(), storeID, productID, value.id, deviceID, -take, running, saleID, businessAt, userID); err != nil {
			return err
		}
	}
	if remaining > 0 {
		return ErrInsufficientStock
	}
	return nil
}

func (r *Repository) Get(ctx context.Context, storeID, id string) (Detail, error) {
	return getDetailPool(ctx, r.db, storeID, id)
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func getDetailPool(ctx context.Context, q querier, storeID, id string) (Detail, error) {
	return scanDetail(ctx, q, storeID, id)
}
func getDetailTx(ctx context.Context, q querier, storeID, id string) (Detail, error) {
	return scanDetail(ctx, q, storeID, id)
}
func scanDetail(ctx context.Context, q querier, storeID, id string) (Detail, error) {
	var d Detail
	err := q.QueryRow(ctx, `SELECT id,store_id,device_id,shift_id,cashier_id,customer_id,number,device_sequence,subtotal,item_discount,transaction_discount,rounding,total,cost_total,notes,status,business_at,created_at FROM sales WHERE id=$1 AND store_id=$2`, id, storeID).Scan(&d.Sale.ID, &d.Sale.StoreID, &d.Sale.DeviceID, &d.Sale.ShiftID, &d.Sale.CashierID, &d.Sale.CustomerID, &d.Sale.Number, &d.Sale.DeviceSequence, &d.Sale.Subtotal, &d.Sale.ItemDiscount, &d.Sale.TransactionDiscount, &d.Sale.Rounding, &d.Sale.Total, &d.Sale.CostTotal, &d.Sale.Notes, &d.Sale.Status, &d.Sale.BusinessAt, &d.Sale.CreatedAt)
	if err != nil {
		return Detail{}, err
	}
	rows, err := q.Query(ctx, `SELECT id,product_id,product_unit_id,product_name,unit_name,quantity_milli,base_quantity_milli,unit_price,discount,line_total,cost_total FROM sale_items WHERE sale_id=$1 ORDER BY id`, id)
	if err != nil {
		return Detail{}, err
	}
	for rows.Next() {
		var v SaleItem
		if err = rows.Scan(&v.ID, &v.ProductID, &v.ProductUnitID, &v.ProductName, &v.UnitName, &v.QuantityMilli, &v.BaseQuantityMilli, &v.UnitPrice, &v.Discount, &v.LineTotal, &v.CostTotal); err != nil {
			rows.Close()
			return Detail{}, err
		}
		d.Items = append(d.Items, v)
	}
	rows.Close()
	rows, err = q.Query(ctx, `SELECT id,method,amount,reference,direction,tendered_amount,change_amount,paid_at FROM payments WHERE sale_id=$1 ORDER BY created_at`, id)
	if err != nil {
		return Detail{}, err
	}
	for rows.Next() {
		var v Payment
		if err = rows.Scan(&v.ID, &v.Method, &v.Amount, &v.Reference, &v.Direction, &v.TenderedAmount, &v.ChangeAmount, &v.PaidAt); err != nil {
			rows.Close()
			return Detail{}, err
		}
		d.Payments = append(d.Payments, v)
	}
	rows.Close()
	return d, nil
}

func (r *Repository) List(ctx context.Context, storeID, query string, from, to time.Time, limit, offset int) ([]Sale, error) {
	rows, err := r.db.Query(ctx, `SELECT id,store_id,device_id,shift_id,cashier_id,customer_id,number,device_sequence,subtotal,item_discount,transaction_discount,rounding,total,cost_total,notes,status,business_at,created_at FROM sales WHERE store_id=$1 AND ($2='' OR number ILIKE '%'||$2||'%') AND business_at>=$3 AND business_at<$4 ORDER BY business_at DESC LIMIT $5 OFFSET $6`, storeID, query, from, to, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Sale{}
	for rows.Next() {
		var v Sale
		if err = rows.Scan(&v.ID, &v.StoreID, &v.DeviceID, &v.ShiftID, &v.CashierID, &v.CustomerID, &v.Number, &v.DeviceSequence, &v.Subtotal, &v.ItemDiscount, &v.TransactionDiscount, &v.Rounding, &v.Total, &v.CostTotal, &v.Notes, &v.Status, &v.BusinessAt, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func requireOpenShiftTx(ctx context.Context, tx pgx.Tx, storeID, deviceID, shiftID string) error {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cash_shifts WHERE id=$1 AND store_id=$2 AND device_id=NULLIF($3,'')::uuid AND status='open')`, shiftID, storeID, deviceID).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrShiftRequired
	}
	return nil
}

func proportionalSaleAmount(total, weight, sum int64) (int64, error) {
	if total < 0 || weight < 0 || sum <= 0 || weight > sum {
		return 0, ErrInvalidSale
	}
	return total * weight / sum, nil
}

func (r *Repository) Return(ctx context.Context, storeID, userID, deviceID, saleID string, in ReturnInput) (string, int64, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback(ctx)
	var status string
	var saleTotal, saleNetLineTotal int64
	if err = tx.QueryRow(ctx, `SELECT status,total,subtotal-item_discount FROM sales WHERE id=$1 AND store_id=$2 FOR UPDATE`, saleID, storeID).Scan(&status, &saleTotal, &saleNetLineTotal); err != nil {
		return "", 0, err
	}
	if status != "completed" && status != "returned" {
		return "", 0, ErrConflict
	}
	returnID := uuid.NewString()
	if _, err = tx.Exec(ctx, `INSERT INTO return_transactions(id,store_id,return_type,source_id,total,reason,created_by,approved_by) VALUES($1,$2,'sale',$3,0,$4,$5,$5)`, returnID, storeID, saleID, in.Reason, userID); err != nil {
		return "", 0, err
	}
	var total int64
	for _, item := range in.Items {
		var productID string
		var soldQty, baseQty, lineTotal int64
		var trackBatch bool
		var productKind string
		if err = tx.QueryRow(ctx, `SELECT si.product_id,si.quantity_milli,si.base_quantity_milli,si.line_total,p.track_batch,p.product_kind FROM sale_items si JOIN products p ON p.id=si.product_id WHERE si.id=$1 AND si.sale_id=$2`, item.SaleItemID, saleID).Scan(&productID, &soldQty, &baseQty, &lineTotal, &trackBatch, &productKind); err != nil {
			return "", 0, err
		}
		var returned int64
		if err = tx.QueryRow(ctx, `SELECT COALESCE(sum(ri.quantity_milli),0)::bigint FROM return_items ri JOIN return_transactions rt ON rt.id=ri.return_id WHERE rt.source_id=$1 AND ri.source_item_id=$2`, saleID, item.SaleItemID).Scan(&returned); err != nil {
			return "", 0, err
		}
		if item.QuantityMilli+returned > soldQty {
			return "", 0, ErrInvalidSale
		}
		baseReturn := item.QuantityMilli * baseQty / soldQty
		itemNetAmount, allocationErr := proportionalSaleAmount(saleTotal, lineTotal, saleNetLineTotal)
		if allocationErr != nil {
			return "", 0, allocationErr
		}
		amount := item.QuantityMilli * itemNetAmount / soldQty
		total += amount
		if _, err = tx.Exec(ctx, `INSERT INTO return_items(return_id,source_item_id,product_id,quantity_milli,base_quantity_milli,amount) VALUES($1,$2,$3,$4,$5,$6)`, returnID, item.SaleItemID, productID, item.QuantityMilli, baseReturn, amount); err != nil {
			return "", 0, err
		}
		// Menu yang sudah disiapkan tidak mengembalikan bahan ke stok saat retur.
		if productKind == "menu" || productKind == "service" {
			continue
		}
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, productID); err != nil {
			return "", 0, err
		}
		var balance int64
		if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT balance_after_milli FROM stock_movements WHERE product_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1),0)::bigint`, productID).Scan(&balance); err != nil {
			return "", 0, err
		}
		var batchID any
		if trackBatch {
			var id string
			if err = tx.QueryRow(ctx, `INSERT INTO stock_batches(store_id,product_id,batch_number,quantity_milli) VALUES($1,$2,$3,$4) ON CONFLICT(store_id,product_id,batch_number) DO UPDATE SET quantity_milli=stock_batches.quantity_milli+EXCLUDED.quantity_milli RETURNING id`, storeID, productID, "RETURN-"+returnID, baseReturn).Scan(&id); err != nil {
				return "", 0, err
			}
			batchID = id
		}
		if _, err = tx.Exec(ctx, `INSERT INTO stock_movements(id,store_id,product_id,batch_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reference_id,reason,occurred_at,created_by) VALUES($1,$2,$3,$4,NULLIF($5,'')::uuid,'sale_return',$6,$7,'sale_return',$8,$9,now(),$10)`, uuid.NewString(), storeID, productID, batchID, deviceID, baseReturn, balance+baseReturn, returnID, in.Reason, userID); err != nil {
			return "", 0, err
		}
	}
	var alreadyReturned int64
	if err = tx.QueryRow(ctx, `SELECT COALESCE(sum(total),0)::bigint FROM return_transactions WHERE return_type='sale' AND source_id=$1 AND id<>$2`, saleID, returnID).Scan(&alreadyReturned); err != nil {
		return "", 0, err
	}
	if alreadyReturned+total > saleTotal {
		return "", 0, ErrInvalidSale
	}
	if _, err = tx.Exec(ctx, `UPDATE return_transactions SET total=$2 WHERE id=$1`, returnID, total); err != nil {
		return "", 0, err
	}
	if in.RefundMethod == "debt" {
		var receivableID string
		var balance int64
		if err = tx.QueryRow(ctx, `SELECT id,balance FROM receivables WHERE sale_id=$1 AND status='open' FOR UPDATE`, saleID).Scan(&receivableID, &balance); err != nil {
			return "", 0, err
		}
		if total > balance {
			return "", 0, ErrInvalidSale
		}
		newBalance := balance - total
		newStatus := "open"
		if newBalance == 0 {
			newStatus = "cancelled"
		}
		if _, err = tx.Exec(ctx, `UPDATE receivables SET original_amount=original_amount-$2,balance=$3,status=$4,updated_at=now() WHERE id=$1`, receivableID, total, newBalance, newStatus); err != nil {
			return "", 0, err
		}
	} else {
		if in.RefundMethod == "cash" {
			if in.ShiftID == nil || *in.ShiftID == "" {
				return "", 0, ErrShiftRequired
			}
			if err = requireOpenShiftTx(ctx, tx, storeID, deviceID, *in.ShiftID); err != nil {
				return "", 0, err
			}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO payments(store_id,sale_id,shift_id,method,amount,reference,direction,received_by,tendered_amount,change_amount) VALUES($1,$2,$3,$4,$5,$6,'out',$7,$5,0)`, storeID, saleID, in.ShiftID, in.RefundMethod, total, "return:"+returnID, userID); err != nil {
			return "", 0, err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE sales SET status='returned' WHERE id=$1`, saleID); err != nil {
		return "", 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", 0, err
	}
	return returnID, total, nil
}

func (r *Repository) Void(ctx context.Context, storeID, userID, deviceID, saleID, reason string) (string, int64, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback(ctx)
	var status string
	var saleTotal int64
	if err = tx.QueryRow(ctx, `SELECT status,total FROM sales WHERE id=$1 AND store_id=$2 FOR UPDATE`, saleID, storeID).Scan(&status, &saleTotal); err != nil {
		return "", 0, err
	}
	if status != "completed" {
		return "", 0, ErrConflict
	}
	returnID := uuid.NewString()
	if _, err = tx.Exec(ctx, `INSERT INTO return_transactions(id,store_id,return_type,source_id,total,reason,created_by,approved_by) VALUES($1,$2,'sale',$3,$4,$5,$6,$6)`, returnID, storeID, saleID, saleTotal, reason, userID); err != nil {
		return "", 0, err
	}
	rows, err := tx.Query(ctx, `SELECT si.id,si.product_id,si.quantity_milli,si.base_quantity_milli,si.line_total,p.track_batch,p.product_kind FROM sale_items si JOIN products p ON p.id=si.product_id WHERE si.sale_id=$1 ORDER BY si.product_id`, saleID)
	if err != nil {
		return "", 0, err
	}
	type voidItem struct {
		id, productID          string
		quantity, base, amount int64
		trackBatch             bool
		productKind            string
	}
	var items []voidItem
	for rows.Next() {
		var v voidItem
		if err = rows.Scan(&v.id, &v.productID, &v.quantity, &v.base, &v.amount, &v.trackBatch, &v.productKind); err != nil {
			rows.Close()
			return "", 0, err
		}
		items = append(items, v)
	}
	rows.Close()
	for _, item := range items {
		if _, err = tx.Exec(ctx, `INSERT INTO return_items(return_id,source_item_id,product_id,quantity_milli,base_quantity_milli,amount) VALUES($1,$2,$3,$4,$5,$6)`, returnID, item.id, item.productID, item.quantity, item.base, item.amount); err != nil {
			return "", 0, err
		}
		if item.productKind == "menu" || item.productKind == "service" {
			continue
		}
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, item.productID); err != nil {
			return "", 0, err
		}
		var balance int64
		if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT balance_after_milli FROM stock_movements WHERE product_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1),0)::bigint`, item.productID).Scan(&balance); err != nil {
			return "", 0, err
		}
		var batchID any
		if item.trackBatch {
			var id string
			if err = tx.QueryRow(ctx, `INSERT INTO stock_batches(store_id,product_id,batch_number,quantity_milli) VALUES($1,$2,$3,$4) ON CONFLICT(store_id,product_id,batch_number) DO UPDATE SET quantity_milli=stock_batches.quantity_milli+EXCLUDED.quantity_milli RETURNING id`, storeID, item.productID, "RETURN-"+returnID, item.base).Scan(&id); err != nil {
				return "", 0, err
			}
			batchID = id
		}
		if _, err = tx.Exec(ctx, `INSERT INTO stock_movements(id,store_id,product_id,batch_id,device_id,movement_type,quantity_milli,balance_after_milli,reference_type,reference_id,reason,occurred_at,created_by) VALUES($1,$2,$3,$4,NULLIF($5,'')::uuid,'sale_return',$6,$7,'sale_void',$8,$9,now(),$10)`, uuid.NewString(), storeID, item.productID, batchID, deviceID, item.base, balance+item.base, returnID, reason, userID); err != nil {
			return "", 0, err
		}
	}
	payments, err := tx.Query(ctx, `SELECT shift_id,method,amount,reference FROM payments WHERE sale_id=$1 AND direction='in'`, saleID)
	if err != nil {
		return "", 0, err
	}
	for payments.Next() {
		var shiftID *string
		var method, reference string
		var amount int64
		if err = payments.Scan(&shiftID, &method, &amount, &reference); err != nil {
			payments.Close()
			return "", 0, err
		}
		if method == "debt" {
			if _, err = tx.Exec(ctx, `UPDATE receivables SET balance=0,status='cancelled',updated_at=now() WHERE sale_id=$1 AND status='open'`, saleID); err != nil {
				payments.Close()
				return "", 0, err
			}
			continue
		}
		if _, err = tx.Exec(ctx, `INSERT INTO payments(store_id,sale_id,shift_id,method,amount,reference,direction,received_by,tendered_amount,change_amount) VALUES($1,$2,$3,$4,$5,$6,'out',$7,$5,0)`, storeID, saleID, shiftID, method, amount, "void:"+reference, userID); err != nil {
			payments.Close()
			return "", 0, err
		}
	}
	payments.Close()
	if _, err = tx.Exec(ctx, `UPDATE sales SET status='voided' WHERE id=$1`, saleID); err != nil {
		return "", 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", 0, err
	}
	return returnID, saleTotal, nil
}

func (r *Repository) Receipt(ctx context.Context, storeID, saleID string) (map[string]any, error) {
	detail, err := r.Get(ctx, storeID, saleID)
	if err != nil {
		return nil, err
	}
	var storeName, address, phone, footer string
	if err = r.db.QueryRow(ctx, `SELECT name,address,phone,receipt_footer FROM stores WHERE id=$1`, storeID).Scan(&storeName, &address, &phone, &footer); err != nil {
		return nil, err
	}
	return map[string]any{"store": map[string]any{"name": storeName, "address": address, "phone": phone, "footer": footer}, "transaction": detail, "print_profile": "ESC/POS-58-or-80mm"}, nil
}
