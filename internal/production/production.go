// Package production mengurus produksi batch dari bahan baku menjadi produk jadi.
package production

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/catalog"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

// ProductionOrderRequest adalah input POST /api/v1/production-orders.
type ProductionOrderRequest struct {
	ProductUnitID uuid.UUID `json:"product_unit_id"`
	Quantity      num.Qty   `json:"quantity"`
	Notes         string    `json:"notes"`
	ProducedAt    time.Time `json:"produced_at"`
}

// ProductionItem adalah satu bahan yang dikonsumsi dalam produksi.
type ProductionItem struct {
	ID                      uuid.UUID `json:"id"`
	IngredientProductUnitID uuid.UUID `json:"ingredient_product_unit_id"`
	IngredientName          string    `json:"ingredient_name"`
	Qty                     num.Qty   `json:"qty"`
	CostRp                  num.Money `json:"cost_rp"`
}

// ProductionOrderSummary adalah ringkasan untuk daftar produksi.
type ProductionOrderSummary struct {
	ID            uuid.UUID `json:"id"`
	Number        string    `json:"number"`
	ProductID     uuid.UUID `json:"product_id"`
	ProductUnitID uuid.UUID `json:"product_unit_id"`
	ProductName   string    `json:"product_name"`
	UnitName      string    `json:"unit_name"`
	Quantity      num.Qty   `json:"quantity"`
	CogsRp        num.Money `json:"cogs_rp"`
	Notes         *string   `json:"notes"`
	ProducedAt    time.Time `json:"produced_at"`
	CreatedAt     time.Time `json:"created_at"`
}

// ProductionOrder adalah respons lengkap satu produksi.
type ProductionOrder struct {
	ProductionOrderSummary
	Items    []ProductionItem             `json:"items"`
	Affected []inventory.OperationVersion `json:"affected_inventory_versions,omitempty"`
}

const summaryQuery = `SELECT t.id,t.number,t.product_id,t.product_unit_id,p.name,u.name,t.quantity,t.cogs_rp,t.notes,t.produced_at,t.created_at
	FROM production_orders t
	JOIN products p ON p.id=t.product_id
	JOIN product_units pu ON pu.id=t.product_unit_id
	JOIN units u ON u.id=pu.unit_id`

func scanSummary(row pgx.Row) (s ProductionOrderSummary, err error) {
	err = row.Scan(&s.ID, &s.Number, &s.ProductID, &s.ProductUnitID, &s.ProductName, &s.UnitName, &s.Quantity, &s.CogsRp, &s.Notes, &s.ProducedAt, &s.CreatedAt)
	return s, err
}

func loadOrder(ctx context.Context, q db.Querier, id uuid.UUID) (ProductionOrder, error) {
	var out ProductionOrder
	s, err := scanSummary(q.QueryRow(ctx, summaryQuery+` WHERE t.id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return out, httpx.NotFound()
	}
	if err != nil {
		return out, err
	}
	out.ProductionOrderSummary = s
	rows, err := q.Query(ctx,
		`SELECT poi.id, poi.ingredient_product_unit_id, p.name||' — '||u.name, poi.qty, poi.cost_rp
		   FROM production_order_items poi
		   JOIN product_units pu ON pu.id=poi.ingredient_product_unit_id
		   JOIN units u ON u.id=pu.unit_id
		   JOIN products p ON p.id=pu.product_id
		  WHERE poi.production_order_id=$1 ORDER BY poi.id`, id)
	if err != nil {
		return out, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ProductionItem])
	if err != nil {
		return out, err
	}
	if items == nil {
		items = []ProductionItem{}
	}
	out.Items = items
	return out, nil
}

// itemRecord melacak satu bahan beserta biayanya sebelum ditulis ke DB.
type itemRecord struct {
	id                      uuid.UUID
	ingredientProductUnitID uuid.UUID
	ingredientProductID     uuid.UUID
	qty                     num.Qty
	cost                    num.Money
}

// postProduction menjalankan seluruh logika produksi batch di dalam transaksi.
func (h *handler) postProduction(ctx context.Context, tx pgx.Tx, actor auth.Actor, in ProductionOrderRequest) (ProductionOrder, error) {
	var out ProductionOrder

	// Validasi dasar.
	if !in.Quantity.IsPositive() {
		return out, httpx.Invalid("quantity", "harus lebih dari 0")
	}
	if in.ProducedAt.IsZero() {
		return out, httpx.Invalid("produced_at", "wajib diisi")
	}
	notes, err := httpx.OptionalText("notes", in.Notes, 500)
	if err != nil {
		return out, err
	}

	// Resolusi product_unit_id → product_id, inventory_mode, unit factor.
	var finishedProductID uuid.UUID
	var productMode string
	var unitFactor num.Qty
	err = tx.QueryRow(ctx,
		`SELECT p.id, p.inventory_mode, pu.factor
		   FROM product_units pu
		   JOIN products p ON p.id = pu.product_id
		  WHERE pu.id = $1`, in.ProductUnitID).Scan(&finishedProductID, &productMode, &unitFactor)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, httpx.Invalid("product_unit_id", "unit produk tidak ditemukan")
	}
	if err != nil {
		return out, err
	}

	// Hanya produk POOL yang dapat diproduksi lewat modul ini.
	if productMode != inventory.Pool {
		return out, httpx.Unprocessable("INVALID_INVENTORY_MODE", "Produk harus bermode POOL untuk diproduksi.")
	}

	// Muat resep: harus ada minimal satu baris.
	recipe, err := catalog.LoadRecipe(ctx, tx, finishedProductID)
	if err != nil {
		return out, err
	}
	if len(recipe) == 0 {
		return out, httpx.Unprocessable("NO_RECIPE", "Produk tidak memiliki resep.")
	}

	// Resolusi unit bahan → product_id bahan.
	ingredientUnitIDs := make([]uuid.UUID, len(recipe))
	for i, line := range recipe {
		ingredientUnitIDs[i] = line.IngredientProductUnitID
	}
	units, err := inventory.ResolveUnits(ctx, tx, ingredientUnitIDs)
	if err != nil {
		return out, err
	}

	// Kumpulkan semua product_id untuk dikunci (bahan + produk jadi), urut UUID.
	lockIDs := []uuid.UUID{finishedProductID}
	seen := map[uuid.UUID]bool{finishedProductID: true}
	for _, u := range units {
		if !seen[u.ProductID] {
			seen[u.ProductID] = true
			lockIDs = append(lockIDs, u.ProductID)
		}
	}
	slices.SortFunc(lockIDs, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })

	// Kunci inventori.
	states, err := inventory.Lock(ctx, tx, lockIDs)
	if err != nil {
		return out, err
	}

	// Hitung kuantitas dasar yang diproduksi = quantity × unit factor.
	baseProduced := in.Quantity.Mul(unitFactor.Decimal)

	// Siapkan item records; kelompokkan per produk bahan untuk Issue.
	items := make([]itemRecord, len(recipe))
	groupItems := map[uuid.UUID][]int{} // ingredient product_id → index dalam items
	for i, line := range recipe {
		u := units[line.IngredientProductUnitID]
		neededQty := num.Qty{Decimal: baseProduced.Mul(line.QtyPerBaseUnit.Decimal)}
		items[i] = itemRecord{
			id:                      uuid.New(),
			ingredientProductUnitID: line.IngredientProductUnitID,
			ingredientProductID:     u.ProductID,
			qty:                     neededQty,
		}
		groupItems[u.ProductID] = append(groupItems[u.ProductID], i)
	}

	// Issue tiap kelompok bahan; kumpulkan gerakan dan total COGS.
	var allMoves []inventory.Movement
	var totalCost num.Money

	for pID, idxs := range groupItems {
		s := states[pID]
		issueLines := make([]inventory.IssueLine, len(idxs))
		for j, idx := range idxs {
			issueLines[j] = inventory.IssueLine{
				SourceItemID:  items[idx].id,
				ProductUnitID: items[idx].ingredientProductUnitID,
				Quantity:      items[idx].qty,
				LineNo:        j + 1,
			}
		}
		moves, cogs, err := s.Issue("PRODUCTION_CONSUME", issueLines)
		if err != nil {
			return out, err
		}
		allMoves = append(allMoves, moves...)
		for sourceItemID, cost := range cogs {
			for k := range items {
				if items[k].id == sourceItemID {
					items[k].cost = cost
					totalCost, err = num.AddMoney(totalCost, cost)
					if err != nil {
						return out, err
					}
					break
				}
			}
		}
	}

	// Receive produk jadi dengan total COGS bahan sebagai nilai perolehan.
	orderID := uuid.New()
	finishedState := states[finishedProductID]
	receiveMove, err := finishedState.Receive("PRODUCTION_OUTPUT", orderID, in.ProductUnitID, in.Quantity, totalCost)
	if err != nil {
		return out, err
	}
	allMoves = append(allMoves, receiveMove)

	// Simpan ledger dan saldo inventori.
	versions, err := inventory.Save(ctx, tx, "PRODUCTION", orderID, states, allMoves)
	if err != nil {
		return out, err
	}

	// Generate nomor urut (dipanggil sesudah Lock agar tidak memperlama kunci).
	var sequence int64
	if err := tx.QueryRow(ctx, `SELECT next_number('production')`).Scan(&sequence); err != nil {
		return out, err
	}
	number := fmt.Sprintf("PRD-%06d", sequence)

	// INSERT production_orders. outlet_id dan business_id diambil dari sesi DB.
	if _, err := tx.Exec(ctx,
		`INSERT INTO production_orders
		   (id, number, outlet_id, business_id, product_id, product_unit_id,
		    quantity, cogs_rp, notes, produced_at, created_by)
		 VALUES ($1, $2, app_outlet_id(), app_business_id(), $3, $4, $5, $6, NULLIF($7,''), $8, $9)`,
		orderID, number, finishedProductID, in.ProductUnitID,
		in.Quantity, totalCost, notes, in.ProducedAt, actor.UserID); err != nil {
		return out, err
	}

	// INSERT production_order_items (satu baris per bahan).
	for _, item := range items {
		if _, err := tx.Exec(ctx,
			`INSERT INTO production_order_items
			   (id, production_order_id, ingredient_product_unit_id, qty, cost_rp)
			 VALUES ($1, $2, $3, $4, $5)`,
			item.id, orderID, item.ingredientProductUnitID, item.qty, item.cost); err != nil {
			return out, err
		}
	}

	// Muat order yang baru dibuat untuk menyusun respons.
	out, err = loadOrder(ctx, tx, orderID)
	if err != nil {
		return out, err
	}
	out.Affected = inventory.AffectedVersions(versions)

	// Catat jejak audit.
	if err := audit.Append(ctx, tx, audit.Event{
		ActorID:    &actor.UserID,
		Action:     "production.post",
		EntityType: "production_order",
		EntityID:   &orderID,
		After:      out.ProductionOrderSummary,
	}); err != nil {
		return out, err
	}

	return out, nil
}

// PostProduction creates a production order from outside an HTTP handler.
func PostProduction(ctx context.Context, tx pgx.Tx, d httpx.Deps, actor auth.Actor, in ProductionOrderRequest) (ProductionOrder, error) {
	return (&handler{d}).postProduction(ctx, tx, actor, in)
}
