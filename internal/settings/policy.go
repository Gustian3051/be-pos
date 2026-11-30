// Package settings mengurus profil toko, kelayakan penjualan terbatas dan
// terminal kasir.
package settings

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/platform/db"
)

// Policy adalah baris toko yang menentukan kepatuhan dan laporan.
type Policy struct {
	Eligible      bool
	PolicyVersion int64
	StoreName     string
	Address       string
	Timezone      string
}

// LockPolicy mengunci baris toko: shared untuk transaksi yang membaca aturan,
// exclusive saat aturan diubah.
func LockPolicy(ctx context.Context, tx pgx.Tx, exclusive bool) (Policy, error) {
	lock := " FOR SHARE"
	if exclusive {
		lock = " FOR UPDATE"
	}
	return scanPolicy(tx.QueryRow(ctx, policyQuery+lock))
}

// ReadPolicy membaca tanpa lock, untuk transaksi read-only.
func ReadPolicy(ctx context.Context, q db.Querier) (Policy, error) {
	return scanPolicy(q.QueryRow(ctx, policyQuery))
}

const policyQuery = `SELECT restricted_sales_eligible,policy_version,name,address,timezone FROM outlets WHERE id=app_outlet_id()`

func scanPolicy(row pgx.Row) (Policy, error) {
	var p Policy
	err := row.Scan(&p.Eligible, &p.PolicyVersion, &p.StoreName, &p.Address, &p.Timezone)
	return p, err
}
