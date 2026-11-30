package cashier

import "github.com/pos/backend/internal/inventory"

// Checks memastikan kas ekspektasi shift tertutup cocok dengan mutasinya.
var Checks = []inventory.Check{
	{Name: "shift_cash", Query: `SELECT s.id::text, format('ekspektasi %s, mutasi %s', s.expected_cash_rp, s.opening_cash_rp + m.total)
		FROM cashier_sessions s
		JOIN LATERAL (SELECT coalesce(sum(CASE direction WHEN 'IN' THEN amount_rp ELSE -amount_rp END),0) AS total
			FROM cash_movements WHERE cashier_session_id=s.id) m ON true
		WHERE s.status='CLOSED' AND s.expected_cash_rp <> s.opening_cash_rp + m.total`},
	{Name: "cash_entry_movement", Query: `SELECT e.id::text, format('catatan %s %s, mutasi %s %s', e.direction, e.amount_rp, m.direction, m.amount_rp)
		FROM cash_entries e LEFT JOIN cash_movements m ON m.source_type='CASH_ENTRY' AND m.source_id=e.id
		WHERE m.id IS NULL OR m.amount_rp <> e.amount_rp OR m.direction <> e.direction`},
}
