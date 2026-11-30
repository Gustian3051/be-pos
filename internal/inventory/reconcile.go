package inventory

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/platform/db"
)

type Mismatch struct {
	Check    string
	EntityID string
	Detail   string
}

// Check adalah query yang mengembalikan (entity_id, detail) untuk tiap selisih.
type Check struct {
	Name  string
	Query string
}

var stockChecks = []Check{
	{"ledger_qty", `SELECT i.product_id::text, format('saldo %s, ledger %s', i.base_qty, coalesce(sum(m.base_delta),0))
		FROM inventories i LEFT JOIN stock_movements m ON m.product_id=i.product_id
		GROUP BY i.product_id HAVING i.base_qty <> coalesce(sum(m.base_delta),0)`},
	{"ledger_value", `SELECT i.product_id::text, format('nilai %s, ledger %s', i.value_rp, coalesce(sum(m.value_delta_rp),0))
		FROM inventories i LEFT JOIN stock_movements m ON m.product_id=i.product_id
		GROUP BY i.product_id HAVING i.value_rp <> coalesce(sum(m.value_delta_rp),0)`},
	{"last_movement", `SELECT i.product_id::text, format('saldo %s/%s, mutasi terakhir %s/%s', i.base_qty, i.value_rp, m.qty_after, m.value_after_rp)
		FROM inventories i JOIN LATERAL (SELECT qty_after,value_after_rp FROM stock_movements
			WHERE product_id=i.product_id ORDER BY sequence_no DESC LIMIT 1) m ON true
		WHERE m.qty_after <> i.base_qty OR m.value_after_rp <> i.value_rp`},
	{"ledger_bucket", `SELECT pu.id::text, format('bucket %s, ledger %s', coalesce(b.quantity,0), coalesce(l.total,0))
		FROM product_units pu JOIN products p ON p.id=pu.product_id AND p.inventory_mode='PACKAGED'
		LEFT JOIN inventory_buckets b ON b.product_unit_id=pu.id
		LEFT JOIN (SELECT product_unit_id, sum(bucket_delta) AS total FROM stock_movements GROUP BY product_unit_id) l ON l.product_unit_id=pu.id
		WHERE coalesce(b.quantity,0) <> coalesce(l.total,0)`},
	{"bucket_total", `SELECT i.product_id::text, format('saldo %s, isi bucket %s', i.base_qty, coalesce(sum(b.quantity*pu.factor),0))
		FROM inventories i JOIN products p ON p.id=i.product_id AND p.inventory_mode='PACKAGED'
		LEFT JOIN inventory_buckets b ON b.product_id=i.product_id LEFT JOIN product_units pu ON pu.id=b.product_unit_id
		GROUP BY i.product_id HAVING i.base_qty <> coalesce(sum(b.quantity*pu.factor),0)`},
}

// Reconcile hanya membaca; selisih dilaporkan, tidak pernah diperbaiki.
// extra menambahkan pemeriksaan milik modul lain (dokumen, kas).
func Reconcile(ctx context.Context, q db.Querier, extra ...Check) ([]Mismatch, error) {
	var out []Mismatch
	for _, check := range append(append([]Check{}, stockChecks...), extra...) {
		rows, err := q.Query(ctx, check.Query)
		if err != nil {
			return nil, err
		}
		var id, detail string
		if _, err := pgx.ForEachRow(rows, []any{&id, &detail}, func() error {
			out = append(out, Mismatch{check.Name, id, detail})
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}
