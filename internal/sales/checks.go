package sales

import "github.com/pos/backend/internal/inventory"

// Checks adalah pemeriksaan rekonsiliasi dokumen penjualan.
var Checks = []inventory.Check{
	{Name: "sale_totals", Query: `SELECT s.id::text, format('total %s, baris %s, bayar %s, HPP %s/%s', s.total_rp, i.total, p.total, s.cogs_rp, i.cogs)
		FROM sales s
		JOIN LATERAL (SELECT coalesce(sum(line_total_rp),0) AS total, coalesce(sum(cogs_rp),0) AS cogs FROM sale_items WHERE sale_id=s.id) i ON true
		JOIN LATERAL (SELECT coalesce(sum(amount_rp),0) AS total FROM sale_payments WHERE sale_id=s.id) p ON true
		WHERE s.total_rp <> i.total OR s.total_rp <> p.total OR s.cogs_rp <> i.cogs`},
	{Name: "sale_stock", Query: `SELECT i.id::text, 'baris penjualan tidak cocok dengan ledger'
		FROM sale_items i
		JOIN products p ON p.id = i.product_id
		LEFT JOIN stock_movements m ON m.source_type='SALE' AND m.source_item_id=i.id
		WHERE p.inventory_mode <> 'RECIPE'
		  AND (m.id IS NULL OR m.base_delta <> -i.base_qty OR m.value_delta_rp <> -i.cogs_rp)`},
	{Name: "sale_cash", Query: `SELECT p.id::text, 'pembayaran tunai tidak cocok dengan mutasi kas'
		FROM sale_payments p LEFT JOIN cash_movements m ON m.source_type='SALE_PAYMENT' AND m.source_id=p.id
		WHERE (p.method='CASH' AND (m.id IS NULL OR m.amount_rp <> p.amount_rp OR m.direction <> 'IN'))
		   OR (p.method <> 'CASH' AND m.id IS NOT NULL)`},
	{Name: "sale_return_limit", Query: `SELECT i.id::text, format('jual %s, retur %s; nilai %s, kembali %s', i.quantity, sum(r.quantity), i.line_total_rp, sum(r.refund_rp))
		FROM sale_items i JOIN sale_return_items r ON r.sale_item_id=i.id
		GROUP BY i.id HAVING sum(r.quantity) > i.quantity OR sum(r.refund_rp) > i.line_total_rp OR sum(r.cogs_rp) > i.cogs_rp`},
	{Name: "sale_return_totals", Query: `SELECT t.id::text, format('total %s, baris %s, bayar %s', t.total_rp, i.total, p.total)
		FROM sale_returns t
		JOIN LATERAL (SELECT coalesce(sum(refund_rp),0) AS total, coalesce(sum(cogs_rp),0) AS cogs,
			coalesce(sum(cogs_rp) FILTER (WHERE condition='DAMAGED'),0) AS loss FROM sale_return_items WHERE return_id=t.id) i ON true
		JOIN LATERAL (SELECT coalesce(sum(amount_rp),0) AS total FROM sale_return_payments WHERE return_id=t.id) p ON true
		WHERE t.total_rp <> i.total OR t.total_rp <> p.total OR t.cogs_rp <> i.cogs OR t.loss_rp <> i.loss`},
	{Name: "sale_return_stock", Query: `SELECT i.id::text, 'baris retur tidak cocok dengan ledger'
		FROM sale_return_items i LEFT JOIN stock_movements m ON m.source_type='SALE_RETURN' AND m.source_item_id=i.id
		WHERE (i.condition='SELLABLE' AND (m.id IS NULL OR m.value_delta_rp <> i.cogs_rp)) OR (i.condition='DAMAGED' AND m.id IS NOT NULL)`},
	{Name: "sale_return_cash", Query: `SELECT p.id::text, 'pengembalian tunai tidak cocok dengan mutasi kas'
		FROM sale_return_payments p LEFT JOIN cash_movements m ON m.source_type='SALE_RETURN' AND m.source_id=p.id
		WHERE (p.method='CASH' AND (m.id IS NULL OR m.amount_rp <> p.amount_rp OR m.direction <> 'OUT'))
		   OR (p.method <> 'CASH' AND m.id IS NOT NULL)`},
}
