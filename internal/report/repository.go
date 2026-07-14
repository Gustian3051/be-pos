package report

import (
	"context"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"
)

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }
func (r *Repository) SalesSummary(ctx context.Context, storeID string, from, to time.Time) (map[string]any, error) {
	var transactions, items int64
	var gross, discount, returns, net, cost int64
	e := r.db.QueryRow(ctx, `WITH eligible_sales AS (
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
		FROM return_transactions rt JOIN eligible_sales s ON s.id=rt.source_id WHERE rt.return_type='sale'
	), returned_items AS (
		SELECT COALESCE(sum(ri.base_quantity_milli),0)::bigint AS return_quantity,
			COALESCE(sum(CASE WHEN si.base_quantity_milli>0 THEN ri.base_quantity_milli*si.cost_total/si.base_quantity_milli ELSE 0 END),0)::bigint AS return_cost
		FROM return_items ri JOIN return_transactions rt ON rt.id=ri.return_id
		JOIN eligible_sales s ON s.id=rt.source_id JOIN sale_items si ON si.id=ri.source_item_id
		WHERE rt.return_type='sale'
	)
	SELECT st.transaction_count,it.item_quantity-ri.return_quantity,st.gross_sales,st.discount,rm.return_total,
		st.net_sales-rm.return_total,st.cost_total-ri.return_cost
	FROM sale_totals st CROSS JOIN item_totals it CROSS JOIN return_money rm CROSS JOIN returned_items ri`, storeID, from, to).Scan(&transactions, &items, &gross, &discount, &returns, &net, &cost)
	if e != nil {
		return nil, e
	}
	rows, e := r.db.Query(ctx, `SELECT method,COALESCE(sum(CASE WHEN direction='in' THEN amount ELSE -amount END),0)::bigint FROM payments WHERE store_id=$1 AND paid_at>=$2 AND paid_at<$3 GROUP BY method ORDER BY method`, storeID, from, to)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	payments := map[string]int64{}
	for rows.Next() {
		var method string
		var amount int64
		if e = rows.Scan(&method, &amount); e != nil {
			return nil, e
		}
		payments[method] = amount
	}
	return map[string]any{"from": from, "to": to, "transaction_count": transactions, "item_quantity_milli": items, "gross_sales": gross, "discount": discount, "returns": returns, "net_sales": net, "estimated_cogs": cost, "estimated_gross_profit": net - cost, "payments": payments}, rows.Err()
}
func (r *Repository) ProductSales(ctx context.Context, storeID string, from, to time.Time, limit int, ascending bool) ([]map[string]any, error) {
	order := "DESC"
	if ascending {
		order = "ASC"
	}
	rows, e := r.db.Query(ctx, `WITH sold AS (
		SELECT si.product_id,sum(si.base_quantity_milli)::bigint quantity_milli,sum(si.line_total)::bigint sales_total
		FROM sale_items si JOIN sales s ON s.id=si.sale_id
		WHERE s.store_id=$1 AND s.status IN ('completed','returned') AND s.business_at>=$2 AND s.business_at<$3 GROUP BY si.product_id
	), returned AS (
		SELECT ri.product_id,sum(ri.base_quantity_milli)::bigint quantity_milli,sum(ri.amount)::bigint sales_total
		FROM return_items ri JOIN return_transactions rt ON rt.id=ri.return_id JOIN sales s ON s.id=rt.source_id
		WHERE rt.return_type='sale' AND s.store_id=$1 AND s.status IN ('completed','returned') AND s.business_at>=$2 AND s.business_at<$3 GROUP BY ri.product_id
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
func (r *Repository) Inventory(ctx context.Context, storeID string) ([]map[string]any, error) {
	rows, e := r.db.Query(ctx, `SELECT p.id,p.sku,p.name,u.code,COALESCE(sum(sm.quantity_milli),0)::bigint,p.minimum_stock_milli,COALESCE(pc.average_cost_per_base_milli,0),COALESCE(sum(sm.quantity_milli),0)::bigint*COALESCE(pc.average_cost_per_base_milli,0)/1000 FROM products p JOIN units u ON u.id=p.base_unit_id LEFT JOIN stock_movements sm ON sm.product_id=p.id LEFT JOIN product_costs pc ON pc.product_id=p.id WHERE p.store_id=$1 GROUP BY p.id,u.code,pc.average_cost_per_base_milli ORDER BY p.name`, storeID)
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
	e := r.db.QueryRow(ctx, `SELECT COALESCE(sum(balance) FILTER(WHERE status='open'),0)::bigint,COALESCE(sum(balance) FILTER(WHERE status='open' AND due_date<CURRENT_DATE),0)::bigint FROM receivables WHERE store_id=$1`, storeID).Scan(&total, &overdue)
	if e != nil {
		return nil, e
	}
	return map[string]any{"open_balance": total, "overdue_balance": overdue}, nil
}
func (r *Repository) Payables(ctx context.Context, storeID string) (map[string]any, error) {
	var total, overdue int64
	e := r.db.QueryRow(ctx, `SELECT COALESCE(sum(balance) FILTER(WHERE status='open'),0)::bigint,COALESCE(sum(balance) FILTER(WHERE status='open' AND due_date<CURRENT_DATE),0)::bigint FROM payables WHERE store_id=$1`, storeID).Scan(&total, &overdue)
	if e != nil {
		return nil, e
	}
	return map[string]any{"open_balance": total, "overdue_balance": overdue}, nil
}
