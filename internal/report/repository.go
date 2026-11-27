package report

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pos/backend/internal/platform/parallel"
	"time"
)

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

const summaryConcurrency = 4

func (r *Repository) SalesSummary(ctx context.Context, storeID string, from, to time.Time) (map[string]any, error) {
	var transactions, items int64
	var gross, discount, returns, net, cost int64
	totals := func(ctx context.Context) error {
		return r.db.QueryRow(ctx, `WITH eligible_sales AS (
		SELECT id,subtotal,item_discount,transaction_discount,total,cost_total
		FROM sales WHERE store_id=$1 AND status IN ('completed','returned') AND business_at>=$2 AND business_at<$3
	), sale_totals AS (
		SELECT count(*)::bigint AS transaction_count,COALESCE(sum(subtotal),0)::bigint AS gross_sales,
			COALESCE(sum(item_discount+transaction_discount),0)::bigint AS discount,
			COALESCE(sum(total),0)::bigint AS net_sales,COALESCE(sum(cost_total),0)::bigint AS cost_total
		FROM eligible_sales
	), item_totals AS (
		SELECT COALESCE(sum(si.base_quantity_milli),0)::bigint AS item_quantity
		FROM sale_items si JOIN eligible_sales s ON s.id=si.sale_id
	), return_money AS (
		SELECT COALESCE(sum(rt.total),0)::bigint AS return_total
		FROM return_transactions rt JOIN sales vs ON vs.id=rt.source_id AND vs.status<>'voided' WHERE rt.store_id=$1 AND rt.return_type='sale' AND rt.created_at>=$2 AND rt.created_at<$3
	), returned_items AS (
		SELECT COALESCE(sum(ri.base_quantity_milli),0)::bigint AS return_quantity,
			-- Bahan menu tidak kembali ke stok, jadi HPP-nya tidak dibalik.
			COALESCE(sum(CASE WHEN si.base_quantity_milli>0 AND NOT EXISTS(SELECT 1 FROM products mp WHERE mp.id=si.product_id AND mp.product_kind='menu') THEN ri.base_quantity_milli*si.cost_total/si.base_quantity_milli ELSE 0 END),0)::bigint AS return_cost
		FROM return_items ri JOIN return_transactions rt ON rt.id=ri.return_id
		JOIN sale_items si ON si.id=ri.source_item_id
		JOIN sales vs ON vs.id=si.sale_id AND vs.status<>'voided'
		WHERE rt.store_id=$1 AND rt.return_type='sale' AND rt.created_at>=$2 AND rt.created_at<$3
	)
	SELECT st.transaction_count,it.item_quantity-ri.return_quantity,st.gross_sales,st.discount,rm.return_total,
		st.net_sales-rm.return_total,st.cost_total-ri.return_cost
	FROM sale_totals st CROSS JOIN item_totals it CROSS JOIN return_money rm CROSS JOIN returned_items ri`, storeID, from, to).Scan(&transactions, &items, &gross, &discount, &returns, &net, &cost)
	}
	var personalUseCost, stockOutNonSalesCost int64
	stockCosts := func(ctx context.Context) error {
		return r.db.QueryRow(ctx, `SELECT
		COALESCE(sum(abs(sm.quantity_milli)*COALESCE(sm.cost_per_base_milli,NULLIF(pc.average_cost_per_base_milli,0),pc.last_cost_per_base_milli,0)/1000) FILTER (WHERE sm.movement_type='personal_use'),0)::bigint AS personal_use_cost,
		COALESCE(sum(abs(sm.quantity_milli)*COALESCE(sm.cost_per_base_milli,NULLIF(pc.average_cost_per_base_milli,0),pc.last_cost_per_base_milli,0)/1000) FILTER (WHERE sm.movement_type IN ('personal_use','damage','loss')),0)::bigint AS stock_out_non_sales_cost
		FROM stock_movements sm
		JOIN products p ON p.id=sm.product_id
		LEFT JOIN product_costs pc ON pc.product_id=p.id
		WHERE sm.store_id=$1 AND sm.occurred_at>=$2 AND sm.occurred_at<$3`, storeID, from, to).Scan(&personalUseCost, &stockOutNonSalesCost)
	}
	payments := map[string]int64{}
	paymentMethods := func(ctx context.Context) error {
		rows, err := r.db.Query(ctx, `SELECT method,COALESCE(sum(CASE WHEN direction='in' THEN amount ELSE -amount END),0)::bigint FROM payments WHERE store_id=$1 AND sale_id IS NOT NULL AND method<>'debt' AND paid_at>=$2 AND paid_at<$3 GROUP BY method ORDER BY method`, storeID, from, to)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var method string
			var amount int64
			if err = rows.Scan(&method, &amount); err != nil {
				return err
			}
			payments[method] = amount
		}
		return rows.Err()
	}
	// Utang: tanpa penjualan yang dibatalkan, dikurangi retur yang memotongnya.
	var debt int64
	outstandingDebt := func(ctx context.Context) error {
		return r.db.QueryRow(ctx, `SELECT
		COALESCE((SELECT sum(p.amount) FROM payments p JOIN sales s ON s.id=p.sale_id WHERE p.store_id=$1 AND p.method='debt' AND p.direction='in' AND s.status<>'voided' AND p.paid_at>=$2 AND p.paid_at<$3),0)
		-COALESCE((SELECT sum(rt.total-COALESCE((SELECT sum(o.amount) FROM payments o WHERE o.sale_id=rt.source_id AND o.direction='out' AND o.reference='return:'||rt.id::text),0))
			FROM return_transactions rt JOIN sales s ON s.id=rt.source_id AND s.status<>'voided'
			WHERE rt.store_id=$1 AND rt.return_type='sale' AND rt.created_at>=$2 AND rt.created_at<$3 AND EXISTS(SELECT 1 FROM receivables rc WHERE rc.sale_id=s.id)),0)`, storeID, from, to).Scan(&debt)
	}
	// Empat query berdiri sendiri; penjualan yang masuk di sela-selanya bisa
	// terhitung di satu angka saja, sama seperti saat dijalankan berurutan.
	if err := parallel.Run(ctx, summaryConcurrency, totals, stockCosts, paymentMethods, outstandingDebt); err != nil {
		return nil, err
	}
	if debt != 0 {
		payments["debt"] = debt
	}
	grossProfitBeforePersonalUse := net - cost
	grossProfit := grossProfitBeforePersonalUse - personalUseCost
	return map[string]any{"from": from, "to": to, "transaction_count": transactions, "item_quantity_milli": items, "gross_sales": gross, "discount": discount, "returns": returns, "net_sales": net, "estimated_cogs": cost, "estimated_gross_profit": grossProfit, "cogs": cost, "personal_use_cost": personalUseCost, "stock_out_non_sales_cost": stockOutNonSalesCost, "gross_profit_before_personal_use": grossProfitBeforePersonalUse, "gross_profit": grossProfit, "payments": payments}, nil
}
func (r *Repository) ProductSales(ctx context.Context, storeID string, from, to time.Time, limit int, ascending bool) ([]map[string]any, error) {
	order := "DESC"
	if ascending {
		order = "ASC"
	}
	rows, e := r.db.Query(ctx, `WITH sold AS (
		SELECT x.product_id,sum(x.base)::bigint quantity_milli,sum(x.net)::bigint sales_total
		FROM (
			-- Total sesudah diskon transaksi dibagi ke baris secara kumulatif.
			SELECT si.product_id,si.base_quantity_milli base,
				(COALESCE(floor(s.total::numeric*sum(si.line_total) OVER w/NULLIF(sum(si.line_total) OVER (PARTITION BY si.sale_id),0)),0)
				 -COALESCE(floor(s.total::numeric*(sum(si.line_total) OVER w-si.line_total)/NULLIF(sum(si.line_total) OVER (PARTITION BY si.sale_id),0)),0))::bigint net
			FROM sale_items si JOIN sales s ON s.id=si.sale_id
			WHERE s.store_id=$1 AND s.status IN ('completed','returned') AND s.business_at>=$2 AND s.business_at<$3
			WINDOW w AS (PARTITION BY si.sale_id ORDER BY si.id)
		) x GROUP BY x.product_id
	), returned AS (
		SELECT ri.product_id,sum(ri.base_quantity_milli)::bigint quantity_milli,sum(ri.amount)::bigint sales_total
		FROM return_items ri JOIN return_transactions rt ON rt.id=ri.return_id
		JOIN sales vs ON vs.id=rt.source_id AND vs.status<>'voided'
		WHERE rt.return_type='sale' AND rt.store_id=$1 AND rt.created_at>=$2 AND rt.created_at<$3 GROUP BY ri.product_id
	)
	SELECT p.id,p.sku,p.name,COALESCE(sold.quantity_milli,0)-COALESCE(returned.quantity_milli,0),COALESCE(sold.sales_total,0)-COALESCE(returned.sales_total,0)
	FROM products p LEFT JOIN sold ON sold.product_id=p.id LEFT JOIN returned ON returned.product_id=p.id
	WHERE p.store_id=$1 ORDER BY 5 `+order+`,p.name LIMIT $4`, storeID, from, to, limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, sku, name string
		var qty, total int64
		if e = rows.Scan(&id, &sku, &name, &qty, &total); e != nil {
			return nil, e
		}
		out = append(out, map[string]any{"product_id": id, "sku": sku, "name": name, "quantity_milli": qty, "sales_total": total})
	}
	return out, rows.Err()
}
func (r *Repository) InventoryOverview(ctx context.Context, storeID string, limit int) (map[string]any, error) {
	if limit < 1 {
		limit = 6
	}
	if limit > 20 {
		limit = 20
	}

	var productCount, lowStockCount, totalStockValue int64
	err := r.db.QueryRow(ctx, `WITH balances AS (
		SELECT p.id,p.minimum_stock_milli,
			COALESCE(balance.balance_after_milli,0)::bigint AS quantity_milli,
			COALESCE(pc.average_cost_per_base_milli,0)::bigint AS average_cost
		FROM products p
		LEFT JOIN LATERAL (
			SELECT sm.balance_after_milli
			FROM stock_movements sm
			WHERE sm.product_id=p.id
			ORDER BY sm.seq DESC
			LIMIT 1
		) balance ON true
		LEFT JOIN product_costs pc ON pc.product_id=p.id
		WHERE p.store_id=$1 AND p.status='active' AND p.product_kind NOT IN ('menu','service')
	)
	SELECT count(*)::bigint,
		count(*) FILTER (WHERE quantity_milli<=minimum_stock_milli)::bigint,
		COALESCE(sum(quantity_milli*average_cost/1000),0)::bigint
	FROM balances`, storeID).Scan(&productCount, &lowStockCount, &totalStockValue)
	if err != nil {
		return nil, err
	}

	rows, err := r.db.Query(ctx, `SELECT p.id,p.sku,p.name,u.code,
		COALESCE(balance.balance_after_milli,0)::bigint,p.minimum_stock_milli,
		COALESCE(balance.balance_after_milli,0)<=p.minimum_stock_milli AS low_stock
	FROM products p
	JOIN units u ON u.id=p.base_unit_id
	LEFT JOIN LATERAL (
		SELECT sm.balance_after_milli
		FROM stock_movements sm
		WHERE sm.product_id=p.id
		ORDER BY sm.seq DESC
		LIMIT 1
	) balance ON true
	WHERE p.store_id=$1 AND p.product_kind NOT IN ('menu','service')
	ORDER BY low_stock DESC,p.name
	LIMIT $2`, storeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []map[string]any{}
	for rows.Next() {
		var id, sku, name, unit string
		var quantity, minimum int64
		var lowStock bool
		if err = rows.Scan(&id, &sku, &name, &unit, &quantity, &minimum, &lowStock); err != nil {
			return nil, err
		}
		items = append(items, map[string]any{
			"product_id": id, "sku": sku, "name": name, "unit": unit,
			"quantity_milli": quantity, "minimum_stock_milli": minimum, "low_stock": lowStock,
		})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}

	return map[string]any{
		"product_count":     productCount,
		"low_stock_count":   lowStockCount,
		"total_stock_value": totalStockValue,
		"items":             items,
	}, nil
}

func (r *Repository) Inventory(ctx context.Context, storeID string) ([]map[string]any, error) {
	rows, e := r.db.Query(ctx, `SELECT p.id,p.sku,p.name,u.code,COALESCE(balance.balance_after_milli,0)::bigint,p.minimum_stock_milli,COALESCE(pc.average_cost_per_base_milli,0),COALESCE(balance.balance_after_milli,0)::bigint*COALESCE(pc.average_cost_per_base_milli,0)/1000 FROM products p JOIN units u ON u.id=p.base_unit_id LEFT JOIN LATERAL (SELECT sm.balance_after_milli FROM stock_movements sm WHERE sm.product_id=p.id ORDER BY sm.seq DESC LIMIT 1) balance ON true LEFT JOIN product_costs pc ON pc.product_id=p.id WHERE p.store_id=$1 AND p.product_kind NOT IN ('menu','service') ORDER BY p.name`, storeID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, sku, name, unit string
		var qty, min, cost, value int64
		if e = rows.Scan(&id, &sku, &name, &unit, &qty, &min, &cost, &value); e != nil {
			return nil, e
		}
		out = append(out, map[string]any{"product_id": id, "sku": sku, "name": name, "unit": unit, "quantity_milli": qty, "minimum_stock_milli": min, "average_cost": cost, "stock_value": value, "low_stock": qty <= min})
	}
	return out, rows.Err()
}
func (r *Repository) Receivables(ctx context.Context, storeID string) (map[string]any, error) {
	var total, overdue int64
	e := r.db.QueryRow(ctx, `SELECT COALESCE(sum(balance) FILTER(WHERE status='open'),0)::bigint,COALESCE(sum(balance) FILTER(WHERE status='open' AND due_date<(now() AT TIME ZONE (SELECT timezone FROM stores WHERE id=$1))::date),0)::bigint FROM receivables WHERE store_id=$1`, storeID).Scan(&total, &overdue)
	if e != nil {
		return nil, e
	}
	return map[string]any{"open_balance": total, "overdue_balance": overdue}, nil
}
func (r *Repository) Payables(ctx context.Context, storeID string) (map[string]any, error) {
	var total, overdue int64
	e := r.db.QueryRow(ctx, `SELECT COALESCE(sum(balance) FILTER(WHERE status='open'),0)::bigint,COALESCE(sum(balance) FILTER(WHERE status='open' AND due_date<(now() AT TIME ZONE (SELECT timezone FROM stores WHERE id=$1))::date),0)::bigint FROM payables WHERE store_id=$1`, storeID).Scan(&total, &overdue)
	if e != nil {
		return nil, e
	}
	return map[string]any{"open_balance": total, "overdue_balance": overdue}, nil
}

func (r *Repository) ProductPrices(ctx context.Context, storeID, tier string) ([]map[string]any, error) {
	if tier != "reseller" && tier != "agent" && tier != "all" {
		tier = "general"
	}
	rows, e := r.db.Query(ctx, `SELECT p.id,p.sku,p.name,u.name,pu.barcode,
		CASE $2 WHEN 'reseller' THEN pu.sale_price_reseller WHEN 'agent' THEN pu.sale_price_agent ELSE pu.sale_price_general END,
		pu.sale_price_general,pu.sale_price_reseller,pu.sale_price_agent
		FROM products p JOIN product_units pu ON pu.product_id=p.id JOIN units u ON u.id=pu.unit_id
		WHERE p.store_id=$1 AND p.status='active'
		ORDER BY p.name,pu.conversion_factor_milli,u.name`, storeID, tier)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, sku, name, unit string
		var barcode *string
		var price, general, reseller, agent int64
		if e = rows.Scan(&id, &sku, &name, &unit, &barcode, &price, &general, &reseller, &agent); e != nil {
			return nil, e
		}
		out = append(out, map[string]any{"product_id": id, "sku": sku, "name": name, "unit": unit, "barcode": barcode, "tier": tier, "sale_price": price, "sale_price_general": general, "sale_price_reseller": reseller, "sale_price_agent": agent})
	}
	return out, rows.Err()
}

func (r *Repository) InventoryMovements(ctx context.Context, storeID string, from, to time.Time, limit int) (map[string]any, error) {
	rows, e := r.db.Query(ctx, `WITH movement_values AS (
		SELECT sm.movement_type,sm.quantity_milli,
			abs(sm.quantity_milli)*COALESCE(sm.cost_per_base_milli,NULLIF(pc.average_cost_per_base_milli,0),pc.last_cost_per_base_milli,0)/1000 AS estimated_value
		FROM stock_movements sm
		JOIN products p ON p.id=sm.product_id
		LEFT JOIN product_costs pc ON pc.product_id=p.id
		WHERE sm.store_id=$1 AND sm.occurred_at>=$2 AND sm.occurred_at<$3
			AND sm.movement_type IN ('personal_use','damage','loss','adjustment','opname','opening')
	)
	SELECT movement_type,COALESCE(sum(quantity_milli),0)::bigint,COALESCE(sum(abs(quantity_milli)),0)::bigint,
		COALESCE(sum(estimated_value),0)::bigint,count(*)::bigint
	FROM movement_values
	GROUP BY movement_type
	ORDER BY movement_type`, storeID, from, to)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	summary := []map[string]any{}
	for rows.Next() {
		var movementType string
		var quantity, absoluteQuantity, value, count int64
		if e = rows.Scan(&movementType, &quantity, &absoluteQuantity, &value, &count); e != nil {
			return nil, e
		}
		summary = append(summary, map[string]any{"movement_type": movementType, "quantity_milli": quantity, "absolute_quantity_milli": absoluteQuantity, "estimated_value": value, "transaction_count": count})
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}

	rows, e = r.db.Query(ctx, `SELECT sm.id,sm.movement_type,p.id,p.sku,p.name,base_u.code,
		COALESCE(input_u.code,base_u.code) AS display_unit,
		COALESCE(sm.unit_quantity_milli,sm.quantity_milli)::bigint AS display_quantity_milli,
		sm.quantity_milli,sm.balance_after_milli,
		abs(sm.quantity_milli)*COALESCE(sm.cost_per_base_milli,NULLIF(pc.average_cost_per_base_milli,0),pc.last_cost_per_base_milli,0)/1000 AS estimated_value,
		sm.reference_type,sm.reference_id,sm.reason,sm.occurred_at
	FROM stock_movements sm
	JOIN products p ON p.id=sm.product_id
	JOIN units base_u ON base_u.id=p.base_unit_id
	LEFT JOIN product_units input_pu ON input_pu.id=sm.product_unit_id
	LEFT JOIN units input_u ON input_u.id=input_pu.unit_id
	LEFT JOIN product_costs pc ON pc.product_id=p.id
	WHERE sm.store_id=$1 AND sm.occurred_at>=$2 AND sm.occurred_at<$3
		AND sm.movement_type IN ('personal_use','damage','loss','adjustment','opname','opening')
	ORDER BY sm.occurred_at DESC,sm.seq DESC
	LIMIT $4`, storeID, from, to, limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	details := []map[string]any{}
	for rows.Next() {
		var id, movementType, productID, sku, name, baseUnit, displayUnit, referenceType, reason string
		var referenceID *string
		var displayQuantity, quantity, balanceAfter, value int64
		var occurredAt time.Time
		if e = rows.Scan(&id, &movementType, &productID, &sku, &name, &baseUnit, &displayUnit, &displayQuantity, &quantity, &balanceAfter, &value, &referenceType, &referenceID, &reason, &occurredAt); e != nil {
			return nil, e
		}
		details = append(details, map[string]any{"id": id, "movement_type": movementType, "product_id": productID, "sku": sku, "name": name, "unit": baseUnit, "display_unit": displayUnit, "display_quantity_milli": displayQuantity, "quantity_milli": quantity, "balance_after_milli": balanceAfter, "estimated_value": value, "reference_type": referenceType, "reference_id": referenceID, "reason": reason, "occurred_at": occurredAt})
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	return map[string]any{"from": from, "to": to, "summary": summary, "details": details}, nil
}

// Location mengembalikan zona waktu toko.
func (r *Repository) Location(ctx context.Context, storeID string) (*time.Location, error) {
	var name string
	if err := r.db.QueryRow(ctx, `SELECT timezone FROM stores WHERE id=$1`, storeID).Scan(&name); err != nil {
		return nil, err
	}
	location, err := time.LoadLocation(name)
	if err != nil {
		return time.FixedZone("WIB", 7*3600), nil
	}
	return location, nil
}
