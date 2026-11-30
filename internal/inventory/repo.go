package inventory

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/compliance"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
)

// Lock mengunci produk, lalu inventory, lalu bucket (urut UUID) sampai commit.
func Lock(ctx context.Context, tx pgx.Tx, productIDs []uuid.UUID) (map[uuid.UUID]*State, error) {
	return read(ctx, tx, productIDs, true)
}

// Load membaca keadaan tanpa mengunci, untuk transaksi read-only.
func Load(ctx context.Context, q db.Querier, productIDs []uuid.UUID) (map[uuid.UUID]*State, error) {
	return read(ctx, q, productIDs, false)
}

func read(ctx context.Context, q db.Querier, productIDs []uuid.UUID, lock bool) (map[uuid.UUID]*State, error) {
	forUpdate := ""
	if lock {
		forUpdate = " FOR UPDATE"
	}
	states := map[uuid.UUID]*State{}

	rows, err := q.Query(ctx, `SELECT id,inventory_mode FROM products WHERE id=ANY($1) ORDER BY id`+forUpdate, productIDs)
	if err != nil {
		return nil, err
	}
	var id uuid.UUID
	var mode string
	if _, err := pgx.ForEachRow(rows, []any{&id, &mode}, func() error {
		states[id] = &State{ProductID: id, Mode: mode, Units: map[uuid.UUID]UnitInfo{}, Buckets: map[uuid.UUID]int64{}}
		return nil
	}); err != nil {
		return nil, err
	}

	rows, err = q.Query(ctx, `SELECT product_id,base_qty,value_rp,version FROM inventories WHERE product_id=ANY($1) ORDER BY product_id`+forUpdate, productIDs)
	if err != nil {
		return nil, err
	}
	var balance State
	if _, err := pgx.ForEachRow(rows, []any{&balance.ProductID, &balance.BaseQty, &balance.Value, &balance.Version}, func() error {
		if s := states[balance.ProductID]; s != nil {
			s.BaseQty, s.Value, s.Version = balance.BaseQty, balance.Value, balance.Version
		}
		return nil
	}); err != nil {
		return nil, err
	}

	rows, err = q.Query(ctx, `SELECT product_id,product_unit_id,quantity FROM inventory_buckets WHERE product_id=ANY($1) ORDER BY product_unit_id`+forUpdate, productIDs)
	if err != nil {
		return nil, err
	}
	var product, unit uuid.UUID
	var quantity int64
	if _, err := pgx.ForEachRow(rows, []any{&product, &unit, &quantity}, func() error {
		states[product].Buckets[unit] = quantity
		return nil
	}); err != nil {
		return nil, err
	}

	rows, err = q.Query(ctx, `SELECT pu.product_id,pu.id,pu.factor,e.child_product_unit_id,coalesce(e.child_count,0)
		FROM product_units pu LEFT JOIN packaging_edges e ON e.parent_product_unit_id=pu.id WHERE pu.product_id=ANY($1)`, productIDs)
	if err != nil {
		return nil, err
	}
	var info UnitInfo
	if _, err := pgx.ForEachRow(rows, []any{&product, &info.ID, &info.Factor, &info.ParentOf, &info.ChildCount}, func() error {
		copied := info
		if info.ParentOf != nil {
			child := *info.ParentOf
			copied.ParentOf = &child
		}
		states[product].Units[info.ID] = copied
		return nil
	}); err != nil {
		return nil, err
	}
	return states, nil
}

// Save menulis ledger dan saldo akhir. State harus berasal dari Lock di
// transaksi yang sama. Versi naik sekali per produk yang bermutasi.
func Save(ctx context.Context, tx pgx.Tx, sourceType string, sourceID uuid.UUID,
	states map[uuid.UUID]*State, moves []Movement) (map[uuid.UUID]int64, error) {
	var touched []uuid.UUID
	for _, m := range moves {
		if !slices.Contains(touched, m.ProductID) {
			touched = append(touched, m.ProductID)
		}
	}
	sequence := map[uuid.UUID]int64{}
	rows, err := tx.Query(ctx, `SELECT product_id,max(sequence_no) FROM stock_movements WHERE product_id=ANY($1) GROUP BY product_id`, touched)
	if err != nil {
		return nil, err
	}
	var product uuid.UUID
	var last int64
	if _, err := pgx.ForEachRow(rows, []any{&product, &last}, func() error {
		sequence[product] = last
		return nil
	}); err != nil {
		return nil, err
	}

	batch := &pgx.Batch{}
	for _, m := range moves {
		sequence[m.ProductID]++
		batch.Queue(`INSERT INTO stock_movements(product_id,product_unit_id,source_type,source_id,source_item_id,movement_kind,
			base_delta,bucket_delta,value_delta_rp,qty_after,value_after_rp,sequence_no) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
			m.ProductID, m.ProductUnitID, sourceType, sourceID, m.SourceItemID, m.Kind,
			m.BaseDelta.String(), m.BucketDelta, m.ValueDelta, m.QtyAfter, m.ValueAfter, sequence[m.ProductID])
	}
	versions := map[uuid.UUID]int64{}
	for _, id := range touched {
		s := states[id]
		s.Version++
		versions[id] = s.Version
		batch.Queue(`UPDATE inventories SET base_qty=$2,value_rp=$3,version=$4,updated_at=now() WHERE product_id=$1`,
			id, s.BaseQty, s.Value, s.Version)
		if s.Mode != Packaged {
			continue
		}
		for unit, quantity := range s.Buckets {
			batch.Queue(`INSERT INTO inventory_buckets(product_id,product_unit_id,quantity) VALUES($1,$2,$3)
				ON CONFLICT (outlet_id, product_unit_id) DO UPDATE SET quantity=excluded.quantity`, id, unit, quantity)
		}
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return nil, err
	}
	return versions, nil
}

// CheckUnpackTargets menolak pembukaan yang menghasilkan satuan terlarang.
func CheckUnpackTargets(ctx context.Context, q db.Querier, steps []UnpackStep) error {
	ids := make([]uuid.UUID, len(steps))
	for i, s := range steps {
		ids[i] = s.ChildProductUnitID
	}
	rows, err := q.Query(ctx, `SELECT c.regulatory_class,pu.restricted_packaging_code FROM product_units pu
		JOIN products p ON p.id=pu.product_id JOIN categories c ON c.id=p.category_id WHERE pu.id=ANY($1)`, ids)
	if err != nil {
		return err
	}
	var class string
	var code *string
	_, err = pgx.ForEachRow(rows, []any{&class, &code}, func() error {
		if !compliance.UnitAllowed(class, code) {
			return httpx.Unprocessable("RESTRICTED_SALE", "Kemasan tidak boleh dibuka menjadi satuan terlarang.")
		}
		return nil
	})
	return err
}
