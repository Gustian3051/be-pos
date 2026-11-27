package sales

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pos/backend/internal/platform/database"
)

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

// maxRounding adalah pembulatan terbesar (rupiah) ke atas maupun ke bawah.
const maxRounding = 999

type pricedItem struct {
	input                            ItemInput
	productID, productName, unitName string
	factor, price, base, line, cost  int64
	trackBatch                       bool
	allowsFraction                   bool
	productKind                      string
}

func (r *Repository) Create(ctx context.Context, storeID, userID, deviceID string, in CreateInput) (detail Detail, replayed bool, err error) {
	err = database.RetrySerializable(ctx, func() error {
		attempt := in
		attempt.Payments = append([]PaymentInput(nil), in.Payments...)
		var attemptErr error
		detail, replayed, attemptErr = r.create(ctx, storeID, userID, deviceID, attempt)
		// Kiriman ganda bersamaan dengan ID sama: ulangi agar jalur replay
		// membandingkan isinya.
		var pgErr *pgconn.PgError
		if errors.As(attemptErr, &pgErr) && pgErr.Code == "23505" {
			detail, replayed, attemptErr = r.create(ctx, storeID, userID, deviceID, attempt)
		}
		return attemptErr
	})
	return detail, replayed, err
}

func (r *Repository) create(ctx context.Context, storeID, userID, deviceID string, in CreateInput) (Detail, bool, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return Detail{}, false, err
	}
	defer tx.Rollback(ctx)
	hash := requestHash(in)
	var existing string
	err = tx.QueryRow(ctx, `SELECT request_hash FROM sales WHERE id=$1`, in.ID).Scan(&existing)
	if err == nil {
		detail, e := getDetailTx(ctx, tx, storeID, in.ID)
		if e == nil && existing != "" && existing != hash {
			return Detail{}, false, ErrSaleIDConflict
		}
		return detail, true, e
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Detail{}, false, err
	}
	if in.BusinessAt.IsZero() {
		in.BusinessAt = time.Now().UTC()
	}
	if !validBusinessTime(in.BusinessAt, in.Offline) {
		return Detail{}, false, ErrInvalidBusinessTime
	}
	if len(in.Items) == 0 || len(in.Payments) == 0 {
		return Detail{}, false, ErrInvalidSale
	}
	// Pembulatan hanya untuk pecahan kecil, bukan jalan lain memberi diskon.
	if in.Rounding > maxRounding || in.Rounding < -maxRounding {
		return Detail{}, false, ErrInvalidSale
	}
	in.ShiftID, in.CustomerID = database.OptionalID(in.ShiftID), database.OptionalID(in.CustomerID)
	if in.ShiftID != nil {
		owned, ownErr := database.ShiftInStore(ctx, tx, storeID, deviceID, *in.ShiftID)
		if ownErr != nil {
			return Detail{}, false, ownErr
		}
		if !owned {
			return Detail{}, false, ErrInvalidReference
		}
	}
	if in.CustomerID != nil {
		var owned bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM customers WHERE id::text=lower($1) AND store_id=$2)`, *in.CustomerID, storeID).Scan(&owned); err != nil {
			return Detail{}, false, err
		}
		if !owned {
			return Detail{}, false, ErrInvalidReference
		}
	}
	var allowNegative, requireDebtApproval bool
	var discountThreshold int
	var debtThreshold int64
	if err = tx.QueryRow(ctx, `SELECT allow_negative_stock,require_debt_approval,discount_approval_threshold_bps,debt_approval_threshold FROM stores WHERE id=$1`, storeID).Scan(&allowNegative, &requireDebtApproval, &discountThreshold, &debtThreshold); err != nil {
		return Detail{}, false, err
	}
	priceAt := in.PriceAt
	if priceAt.IsZero() {
		priceAt = time.Now().UTC()
	}
	var priced []pricedItem
	var subtotal, itemDiscount, costTotal int64
	for _, item := range in.Items {
		var p pricedItem
		p.input = item
		err = tx.QueryRow(ctx, `SELECT p.id,p.name,u.name,pu.conversion_factor_milli,COALESCE((SELECT pr.price FROM price_rules pr WHERE pr.product_unit_id=pu.id AND pr.minimum_quantity_milli<=$3 AND pr.effective_from<=$5 AND (pr.effective_until IS NULL OR pr.effective_until>$5) ORDER BY pr.minimum_quantity_milli DESC,pr.effective_from DESC LIMIT 1),NULLIF(CASE COALESCE(NULLIF($4,''),'general') WHEN 'reseller' THEN pu.sale_price_reseller WHEN 'agent' THEN pu.sale_price_agent ELSE pu.sale_price_general END,0),NULLIF(pu.sale_price_general,0),pu.sale_price),COALESCE(NULLIF(pc.average_cost_per_base_milli,0),pc.last_cost_per_base_milli,0),p.track_batch,u.allows_fraction,p.product_kind FROM product_units pu JOIN products p ON p.id=pu.product_id JOIN units u ON u.id=pu.unit_id LEFT JOIN product_costs pc ON pc.product_id=p.id WHERE pu.id=$1 AND p.store_id=$2 AND p.status='active'`, item.ProductUnitID, storeID, item.QuantityMilli, item.PriceTier, priceAt).Scan(&p.productID, &p.productName, &p.unitName, &p.factor, &p.price, &p.cost, &p.trackBatch, &p.allowsFraction, &p.productKind)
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
			if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT balance_after_milli FROM stock_movements WHERE product_id=$1 ORDER BY seq DESC LIMIT 1),0)::bigint`, p.productID).Scan(&balance); err != nil {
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
			if in.Offline {
				err = requireShiftAtTx(ctx, tx, storeID, deviceID, *in.ShiftID, in.BusinessAt)
			} else {
				err = requireOpenShiftTx(ctx, tx, storeID, deviceID, *in.ShiftID)
			}
			if err != nil {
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
	// Batas dibandingkan tanpa membulatkan persentase diskon ke bawah.
	if !in.Approved && subtotal > 0 && itemDiscount+in.TransactionDiscount > mulDiv(subtotal, int64(discountThreshold), 10000) {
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
		var blocked, inactive bool
		var limit, balance int64
		if err = tx.QueryRow(ctx, `SELECT c.blocked,c.status<>'active',c.credit_limit,COALESCE(sum(r.balance) FILTER(WHERE r.status='open'),0)::bigint FROM customers c LEFT JOIN receivables r ON r.customer_id=c.id WHERE c.id=$1 AND c.store_id=$2 GROUP BY c.id`, *in.CustomerID, storeID).Scan(&blocked, &inactive, &limit, &balance); err != nil {
			return Detail{}, false, err
		}
		if inactive {
			return Detail{}, false, ErrInvalidReference
		}
		if blocked || !in.Approved && (limit > 0 && balance+debtAmount > limit || requireDebtApproval && debtAmount > debtThreshold) {
			return Detail{}, false, ErrApprovalRequired
		}
	}
	// Penggalan ID perangkat: urutan hanya unik di dalam satu perangkat.
	number := fmt.Sprintf("POS-%s-%.8s-%06d", time.Now().In(time.FixedZone("WIB", 7*3600)).Format("20060102"), strings.ReplaceAll(deviceID, "-", ""), in.DeviceSequence)
	_, err = tx.Exec(ctx, `INSERT INTO sales(id,store_id,device_id,shift_id,cashier_id,customer_id,number,device_sequence,subtotal,item_discount,transaction_discount,rounding,total,cost_total,notes,business_at,request_hash) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`, in.ID, storeID, deviceID, in.ShiftID, userID, in.CustomerID, number, in.DeviceSequence, subtotal, itemDiscount, in.TransactionDiscount, in.Rounding, total, costTotal, in.Notes, in.BusinessAt, hash)
	if err != nil {
		return Detail{}, false, err
	}
	stock := stockContext{storeID: storeID, userID: userID, deviceID: deviceID, allowNegative: allowNegative, expiryAt: priceAt}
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
			consumed, consumeErr := consumeRecipeStock(ctx, tx, stock, in.ID, p.productID, p.base, in.BusinessAt)
			if consumeErr != nil {
				return Detail{}, false, consumeErr
			}
			if !consumed {
				return Detail{}, false, ErrInvalidSale
			}
			continue
		}
		if err = consumeStockTx(ctx, tx, stock, in.ID, p.productID, p.base, p.trackBatch, in.BusinessAt); err != nil {
			return Detail{}, false, err
		}
	}
	for _, p := range in.Payments {
		if _, err = tx.Exec(ctx, `INSERT INTO payments(store_id,sale_id,shift_id,method,amount,reference,direction,received_by,paid_at,tendered_amount,change_amount) VALUES($1,$2,$3,$4,$5,$6,'in',$7,$8,$9,$10)`, storeID, in.ID, in.ShiftID, p.Method, p.Amount, p.Reference, userID, in.BusinessAt, p.TenderedAmount, p.ChangeAmount); err != nil {
			return Detail{}, false, err
		}
	}
	if in.Offline && in.ShiftID != nil {
		// Penjualan offline untuk sif yang sudah ditutup mengubah rekapnya.
		var cash int64
		for _, p := range in.Payments {
			if p.Method == "cash" {
				cash += p.Amount
			}
		}
		if cash > 0 {
			if _, err = tx.Exec(ctx, `WITH old AS (SELECT id,expected_amount,difference_amount FROM cash_shifts WHERE id=$1 AND status='closed' FOR UPDATE),
				changed AS (UPDATE cash_shifts c SET expected_amount=c.expected_amount+$2,difference_amount=c.actual_amount-(c.expected_amount+$2) FROM old WHERE c.id=old.id RETURNING c.id,c.expected_amount,c.difference_amount)
				INSERT INTO audit_logs(store_id,actor_id,device_id,action,object_type,object_id,before_data,after_data,reason)
				SELECT $3,$4,NULLIF($5,'')::uuid,'shift.recalculated','cash',changed.id,
					jsonb_build_object('expected_amount',old.expected_amount,'difference_amount',old.difference_amount),
					jsonb_build_object('expected_amount',changed.expected_amount,'difference_amount',changed.difference_amount,'sale_id',$6::text),
					'penjualan offline setelah sif ditutup' FROM changed JOIN old ON old.id=changed.id`, *in.ShiftID, cash, storeID, userID, deviceID, in.ID); err != nil {
				return Detail{}, false, err
			}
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
		if err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT balance_after_milli FROM stock_movements WHERE product_id=$1 ORDER BY seq DESC LIMIT 1),0)::bigint`, v.ingredientID).Scan(&balance); err != nil {
			return false, err
		}
		if balance-v.required < 0 && !allowNegative {
			return false, ErrInsufficientStock
		}
	}
	return len(requirements) > 0, nil
}

func consumeRecipeStock(ctx context.Context, tx pgx.Tx, stock stockContext, saleID, menuProductID string, soldBaseMilli int64, businessAt time.Time) (bool, error) {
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
	if rowsErr := rows.Err(); rowsErr != nil {
		return false, rowsErr
	}
	if len(consumptions) == 0 {
		return false, nil
	}
	for _, value := range consumptions {
		if err = consumeRecipeIngredient(ctx, tx, stock, saleID, value.productID, value.quantity, businessAt); err != nil {
			return false, err
		}
	}
	return true, nil
}

func consumeRecipeIngredient(ctx context.Context, tx pgx.Tx, stock stockContext, saleID, productID string, quantity int64, businessAt time.Time) error {
	var trackBatch bool
	if err := tx.QueryRow(ctx, `SELECT track_batch FROM products WHERE id=$1 AND store_id=$2`, productID, stock.storeID).Scan(&trackBatch); err != nil {
		return err
	}
	return consumeStockTx(ctx, tx, stock, saleID, productID, quantity, trackBatch, businessAt)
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
	if rowsErr := rows.Err(); rowsErr != nil {
		return Detail{}, rowsErr
	}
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
	if rowsErr := rows.Err(); rowsErr != nil {
		return Detail{}, rowsErr
	}
	return d, nil
}

func (r *Repository) List(ctx context.Context, storeID, query string, from, to time.Time, limit, offset int) ([]Sale, error) {
	rows, err := r.db.Query(ctx, `SELECT id,store_id,device_id,shift_id,cashier_id,customer_id,number,device_sequence,subtotal,item_discount,transaction_discount,rounding,total,cost_total,notes,status,business_at,created_at FROM sales WHERE store_id=$1 AND ($2='' OR number ILIKE '%'||$2||'%') AND business_at>=$3 AND business_at<$4 ORDER BY business_at DESC,id LIMIT $5 OFFSET $6`, storeID, query, from, to, limit, offset)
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
	var id string
	err := tx.QueryRow(ctx, `SELECT id FROM cash_shifts WHERE id=$1 AND store_id=$2 AND device_id=NULLIF($3,'')::uuid AND status='open' FOR SHARE`, shiftID, storeID, deviceID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrShiftRequired
	}
	return err
}

// refundShiftTx mengembalikan sif terbuka perangkat untuk pencatatan refund.
func refundShiftTx(ctx context.Context, tx pgx.Tx, storeID, deviceID string, requested *string) (*string, error) {
	if requested = database.OptionalID(requested); requested != nil {
		if err := requireOpenShiftTx(ctx, tx, storeID, deviceID, *requested); err != nil {
			return nil, err
		}
		return requested, nil
	}
	var id string
	err := tx.QueryRow(ctx, `SELECT id FROM cash_shifts WHERE store_id=$1 AND device_id=NULLIF($2,'')::uuid AND status='open'`, storeID, deviceID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// requireShiftAtTx menerima sif perangkat yang masih terbuka, atau yang sudah
// ditutup tetapi sedang terbuka saat transaksi terjadi. Kelonggaran lima menit
// menampung selisih jam perangkat.
func requireShiftAtTx(ctx context.Context, tx pgx.Tx, storeID, deviceID, shiftID string, businessAt time.Time) error {
	var id string
	err := tx.QueryRow(ctx, `SELECT id FROM cash_shifts WHERE id=$1 AND store_id=$2 AND device_id=NULLIF($3,'')::uuid
		AND (status='open' OR closed_at>now()-interval '72 hours' AND $4::timestamptz BETWEEN opened_at-interval '5 minutes' AND closed_at+interval '5 minutes')
		FOR UPDATE`, shiftID, storeID, deviceID, businessAt).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrShiftRequired
	}
	return err
}

// Return mencatat retur. replayed bernilai true bila ID retur sudah pernah
// diproses sehingga tidak ada perubahan baru.
func (r *Repository) Return(ctx context.Context, storeID, userID, deviceID, saleID string, in ReturnInput) (id string, total int64, replayed bool, err error) {
	err = database.RetrySerializable(ctx, func() error {
		var attemptErr error
		id, total, replayed, attemptErr = r.returnOnce(ctx, storeID, userID, deviceID, saleID, in)
		return attemptErr
	})
	return id, total, replayed, err
}

func (r *Repository) returnOnce(ctx context.Context, storeID, userID, deviceID, saleID string, in ReturnInput) (string, int64, bool, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return "", 0, false, err
	}
	defer tx.Rollback(ctx)
	if in.ID != "" {
		var sameSale bool
		var previousTotal int64
		err = tx.QueryRow(ctx, `SELECT store_id=$2 AND return_type='sale' AND source_id::text=lower($3),total FROM return_transactions WHERE id=$1`, in.ID, storeID, saleID).Scan(&sameSale, &previousTotal)
		if err == nil {
			if !sameSale {
				return "", 0, false, ErrConflict
			}
			return in.ID, previousTotal, true, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", 0, false, err
		}
	}
	var status string
	var saleTotal int64
	if err = tx.QueryRow(ctx, `SELECT status,total FROM sales WHERE id=$1 AND store_id=$2 FOR UPDATE`, saleID, storeID).Scan(&status, &saleTotal); err != nil {
		return "", 0, false, err
	}
	if status != "completed" && status != "returned" {
		return "", 0, false, ErrConflict
	}
	returnID := strings.ToLower(in.ID)
	if returnID == "" {
		returnID = uuid.NewString()
	}
	if _, err = tx.Exec(ctx, `INSERT INTO return_transactions(id,store_id,return_type,source_id,total,reason,created_by,approved_by) VALUES($1,$2,'sale',$3,0,$4,$5,$5)`, returnID, storeID, saleID, in.Reason, userID); err != nil {
		return "", 0, false, err
	}
	var total int64
	for _, item := range in.Items {
		var productID string
		var soldQty, baseQty int64
		var trackBatch bool
		var productKind string
		if err = tx.QueryRow(ctx, `SELECT si.product_id,si.quantity_milli,si.base_quantity_milli,p.track_batch,p.product_kind FROM sale_items si JOIN products p ON p.id=si.product_id WHERE si.id=$1 AND si.sale_id=$2`, item.SaleItemID, saleID).Scan(&productID, &soldQty, &baseQty, &trackBatch, &productKind); err != nil {
			return "", 0, false, err
		}
		var returned int64
		if err = tx.QueryRow(ctx, `SELECT COALESCE(sum(ri.quantity_milli),0)::bigint FROM return_items ri JOIN return_transactions rt ON rt.id=ri.return_id WHERE rt.source_id=$1 AND ri.source_item_id=$2`, saleID, item.SaleItemID).Scan(&returned); err != nil {
			return "", 0, false, err
		}
		if returned > soldQty || item.QuantityMilli > soldQty-returned {
			return "", 0, false, ErrInvalidSale
		}
		var itemNet int64
		if err = tx.QueryRow(ctx, `SELECT x.net FROM (`+netItemsSQL+`) x WHERE x.id=$2`, saleID, item.SaleItemID).Scan(&itemNet); err != nil {
			return "", 0, false, err
		}
		// Bagian kumulatif: retur terakhir mengambil sisa pembulatan.
		share := func(value int64) int64 {
			return mulDiv(value, returned+item.QuantityMilli, soldQty) - mulDiv(value, returned, soldQty)
		}
		baseReturn := share(baseQty)
		if baseReturn <= 0 {
			return "", 0, false, ErrInvalidSale
		}
		amount := share(itemNet)
		total += amount
		if _, err = tx.Exec(ctx, `INSERT INTO return_items(return_id,source_item_id,product_id,quantity_milli,base_quantity_milli,amount) VALUES($1,$2,$3,$4,$5,$6)`, returnID, item.SaleItemID, productID, item.QuantityMilli, baseReturn, amount); err != nil {
			return "", 0, false, err
		}
		// Menu yang sudah disiapkan tidak mengembalikan bahan ke stok saat retur.
		if productKind == "menu" || productKind == "service" {
			continue
		}
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, productID); err != nil {
			return "", 0, false, err
		}
		if err = restoreStockTx(ctx, tx, stockContext{storeID: storeID, userID: userID, deviceID: deviceID}, saleID, returnID, "sale_return", productID, baseReturn, trackBatch, in.Reason); err != nil {
			return "", 0, false, err
		}
	}
	var alreadyReturned int64
	if err = tx.QueryRow(ctx, `SELECT COALESCE(sum(total),0)::bigint FROM return_transactions WHERE return_type='sale' AND source_id=$1 AND id<>$2`, saleID, returnID).Scan(&alreadyReturned); err != nil {
		return "", 0, false, err
	}
	if alreadyReturned+total > saleTotal {
		return "", 0, false, ErrInvalidSale
	}
	if _, err = tx.Exec(ctx, `UPDATE return_transactions SET total=$2 WHERE id=$1`, returnID, total); err != nil {
		return "", 0, false, err
	}
	// Retur mengurangi piutang yang masih terbuka lebih dulu; hanya sisanya,
	// sebatas uang yang pernah diterima, yang dikembalikan.
	var receivableID, receivableStatus string
	var balance, instalments int64
	err = tx.QueryRow(ctx, `SELECT id,status,balance,paid_amount FROM receivables WHERE sale_id=$1 FOR UPDATE`, saleID).Scan(&receivableID, &receivableStatus, &balance, &instalments)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", 0, false, err
	}
	var credit int64
	if receivableStatus == "open" {
		credit = min(total, balance)
	}
	refund := total - credit
	if in.RefundMethod == "debt" && (receivableStatus != "open" || refund > 0) {
		return "", 0, false, ErrInvalidSale
	}
	if credit > 0 {
		newStatus := "open"
		if balance == credit {
			newStatus = "cancelled"
			if instalments > 0 {
				newStatus = "paid"
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE receivables SET balance=balance-$2,status=$3,updated_at=now() WHERE id=$1`, receivableID, credit, newStatus); err != nil {
			return "", 0, false, err
		}
	}
	if refund > 0 {
		var received int64
		if err = tx.QueryRow(ctx, `SELECT COALESCE(sum(CASE WHEN direction='in' THEN amount ELSE -amount END),0)::bigint FROM payments WHERE sale_id=$1 AND method<>'debt'`, saleID).Scan(&received); err != nil {
			return "", 0, false, err
		}
		if refund > received+instalments {
			return "", 0, false, ErrInvalidSale
		}
		shiftID := database.OptionalID(in.ShiftID)
		if in.RefundMethod == "cash" {
			if shiftID == nil {
				return "", 0, false, ErrShiftRequired
			}
			if err = requireOpenShiftTx(ctx, tx, storeID, deviceID, *shiftID); err != nil {
				return "", 0, false, err
			}
		} else if shiftID != nil {
			owned, ownErr := database.ShiftInStore(ctx, tx, storeID, deviceID, *shiftID)
			if ownErr != nil {
				return "", 0, false, ownErr
			}
			if !owned {
				return "", 0, false, ErrInvalidReference
			}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO payments(store_id,sale_id,shift_id,method,amount,reference,direction,received_by,tendered_amount,change_amount) VALUES($1,$2,$3,$4,$5,$6,'out',$7,$5,0)`, storeID, saleID, shiftID, in.RefundMethod, refund, "return:"+returnID, userID); err != nil {
			return "", 0, false, err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE sales SET status='returned' WHERE id=$1`, saleID); err != nil {
		return "", 0, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", 0, false, err
	}
	return returnID, total, false, nil
}

func (r *Repository) Void(ctx context.Context, storeID, userID, deviceID, saleID string, in VoidInput) (id string, total int64, err error) {
	err = database.RetrySerializable(ctx, func() error {
		var attemptErr error
		id, total, attemptErr = r.voidOnce(ctx, storeID, userID, deviceID, saleID, in)
		return attemptErr
	})
	return id, total, err
}

func (r *Repository) voidOnce(ctx context.Context, storeID, userID, deviceID, saleID string, in VoidInput) (string, int64, error) {
	reason := in.Reason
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
	// Cicilan tidak terikat ke sale_id sehingga void tidak bisa membaliknya.
	var instalments bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM receivables WHERE sale_id=$1 AND paid_amount>0)`, saleID).Scan(&instalments); err != nil {
		return "", 0, err
	}
	if instalments {
		return "", 0, ErrDebtHasPayments
	}
	returnID := uuid.NewString()
	if _, err = tx.Exec(ctx, `INSERT INTO return_transactions(id,store_id,return_type,source_id,total,reason,created_by,approved_by) VALUES($1,$2,'sale',$3,$4,$5,$6,$6)`, returnID, storeID, saleID, saleTotal, reason, userID); err != nil {
		return "", 0, err
	}
	rows, err := tx.Query(ctx, `SELECT si.id,si.product_id,si.quantity_milli,si.base_quantity_milli,x.net FROM sale_items si JOIN (`+netItemsSQL+`) x ON x.id=si.id WHERE si.sale_id=$1 ORDER BY si.product_id`, saleID)
	if err != nil {
		return "", 0, err
	}
	type voidItem struct {
		id, productID          string
		quantity, base, amount int64
	}
	var items []voidItem
	for rows.Next() {
		var v voidItem
		if err = rows.Scan(&v.id, &v.productID, &v.quantity, &v.base, &v.amount); err != nil {
			rows.Close()
			return "", 0, err
		}
		items = append(items, v)
	}
	rows.Close()
	if rowsErr := rows.Err(); rowsErr != nil {
		return "", 0, rowsErr
	}
	for _, item := range items {
		if _, err = tx.Exec(ctx, `INSERT INTO return_items(return_id,source_item_id,product_id,quantity_milli,base_quantity_milli,amount) VALUES($1,$2,$3,$4,$5,$6)`, returnID, item.id, item.productID, item.quantity, item.base, item.amount); err != nil {
			return "", 0, err
		}
	}
	// Void berarti salah input: semua stok yang terpakai dikembalikan,
	// termasuk bahan menu.
	rows, err = tx.Query(ctx, `SELECT m.product_id,(-sum(m.quantity_milli))::bigint,p.track_batch FROM stock_movements m JOIN products p ON p.id=m.product_id
		WHERE m.reference_type='sale' AND m.reference_id=$1 GROUP BY m.product_id,p.track_batch HAVING sum(m.quantity_milli)<0 ORDER BY m.product_id`, saleID)
	if err != nil {
		return "", 0, err
	}
	type consumedStock struct {
		productID  string
		quantity   int64
		trackBatch bool
	}
	var consumed []consumedStock
	for rows.Next() {
		var v consumedStock
		if err = rows.Scan(&v.productID, &v.quantity, &v.trackBatch); err != nil {
			rows.Close()
			return "", 0, err
		}
		consumed = append(consumed, v)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return "", 0, err
	}
	for _, v := range consumed {
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, v.productID); err != nil {
			return "", 0, err
		}
		if err = restoreStockTx(ctx, tx, stockContext{storeID: storeID, userID: userID, deviceID: deviceID}, saleID, returnID, "sale_void", v.productID, v.quantity, v.trackBatch, reason); err != nil {
			return "", 0, err
		}
	}
	rows, err = tx.Query(ctx, `SELECT method,amount,reference FROM payments WHERE sale_id=$1 AND direction='in' ORDER BY created_at,id`, saleID)
	if err != nil {
		return "", 0, err
	}
	type voidPayment struct {
		method, reference string
		amount            int64
	}
	var received []voidPayment
	for rows.Next() {
		var v voidPayment
		if err = rows.Scan(&v.method, &v.amount, &v.reference); err != nil {
			rows.Close()
			return "", 0, err
		}
		received = append(received, v)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return "", 0, err
	}
	refundShift, err := refundShiftTx(ctx, tx, storeID, deviceID, in.ShiftID)
	if err != nil {
		return "", 0, err
	}
	for _, payment := range received {
		if payment.method == "debt" {
			if _, err = tx.Exec(ctx, `UPDATE receivables SET balance=0,status='cancelled',updated_at=now() WHERE sale_id=$1 AND status='open'`, saleID); err != nil {
				return "", 0, err
			}
			continue
		}
		// Uang keluar dari laci sekarang, jadi dicatat pada sif berjalan.
		if payment.method == "cash" && refundShift == nil {
			return "", 0, ErrShiftRequired
		}
		if _, err = tx.Exec(ctx, `INSERT INTO payments(store_id,sale_id,shift_id,method,amount,reference,direction,received_by,tendered_amount,change_amount) VALUES($1,$2,$3,$4,$5,left($6,128),'out',$7,$5,0)`, storeID, saleID, refundShift, payment.method, payment.amount, "void:"+payment.reference, userID); err != nil {
			return "", 0, err
		}
	}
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
	var storeName, address, phone, footer, logoURL string
	if err = r.db.QueryRow(ctx, `SELECT name,address,phone,receipt_footer,CASE WHEN logo_key='' THEN '' ELSE '/api/v1/admin/store/logo?v='||md5(logo_key) END FROM stores WHERE id=$1`, storeID).Scan(&storeName, &address, &phone, &footer, &logoURL); err != nil {
		return nil, err
	}
	return map[string]any{"store": map[string]any{"name": storeName, "address": address, "phone": phone, "footer": footer, "logo_url": logoURL}, "transaction": detail, "print_profile": "ESC/POS-58-or-80mm"}, nil
}

// ReturnRefund mengembalikan uang yang keluar untuk satu retur.
func (r *Repository) ReturnRefund(ctx context.Context, storeID, returnID string) (int64, error) {
	var amount int64
	err := r.db.QueryRow(ctx, `SELECT COALESCE(sum(amount),0)::bigint FROM payments WHERE store_id=$1 AND direction='out' AND reference='return:'||lower($2)`, storeID, returnID).Scan(&amount)
	return amount, err
}
