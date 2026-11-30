package db_test

import (
	"context"
	"testing"

	"github.com/pos/backend/internal/testkit"
)

// Saldo dicari menurut barang atau satuan tanpa menyebut cabang. Bila primary key
// diawali outlet_id, tiap pencarian membaca seluruh stok toko.
func TestStockBalancesAreIndexedByItem(t *testing.T) {
	pool := testkit.NewDB(t)
	for table, column := range map[string]string{"inventories": "product_id", "inventory_buckets": "product_unit_id"} {
		var leading string
		if err := pool.QueryRow(context.Background(), `SELECT a.attname FROM pg_index i
			JOIN pg_attribute a ON a.attrelid=i.indrelid AND a.attnum=i.indkey[0]
			WHERE i.indrelid=$1::regclass AND i.indisprimary`, table).Scan(&leading); err != nil {
			t.Fatal(err)
		}
		if leading != column {
			t.Errorf("%s: primary key diawali %s, harus %s", table, leading, column)
		}
	}
}
