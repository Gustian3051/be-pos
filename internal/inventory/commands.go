package inventory

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/idempotency"
	"github.com/pos/backend/internal/platform/num"
)

const maxLines = 100

// Changed menandakan versi stok yang diharapkan klien sudah usang.
func Changed(productID uuid.UUID) error {
	return httpx.Conflict("INVENTORY_CHANGED", "Stok sudah berubah. Muat ulang lalu coba lagi.",
		httpx.Detail{Field: "product_id:" + productID.String(), Reason: "stale"})
}

type UnitRow struct {
	ProductID   uuid.UUID
	Step        num.Qty
	Active      bool
	Purchasable bool
	// ProductActive: produk nonaktif tetap boleh dikoreksi.
	ProductActive bool
	InventoryMode string
}

// ResolveUnits membaca pemilik tiap unit. Dipanggil sebelum Lock agar daftar
// produk yang dikunci diketahui; isinya diperiksa ulang setelah terkunci.
func ResolveUnits(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (map[uuid.UUID]UnitRow, error) {
	rows, err := tx.Query(ctx, `SELECT pu.id,pu.product_id,pu.quantity_step,pu.is_active,pu.is_purchasable,p.is_active,p.inventory_mode
		FROM product_units pu JOIN products p ON p.id=pu.product_id WHERE pu.id=ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]UnitRow{}
	var id uuid.UUID
	var u UnitRow
	if _, err := pgx.ForEachRow(rows, []any{&id, &u.ProductID, &u.Step, &u.Active, &u.Purchasable, &u.ProductActive, &u.InventoryMode}, func() error {
		out[id] = u
		return nil
	}); err != nil {
		return nil, err
	}
	for _, requested := range ids {
		if _, ok := out[requested]; !ok {
			return nil, httpx.Invalid("product_unit_id", "unit tidak ditemukan")
		}
	}
	return out, nil
}

// CheckStep memastikan kuantitas positif dan kelipatan step.
func CheckStep(field string, q num.Qty, step num.Qty) error {
	if !q.IsPositive() {
		return httpx.Invalid(field, "harus lebih dari 0")
	}
	if !q.Mod(step.Decimal).IsZero() {
		return httpx.Invalid(field, "bukan kelipatan step unit")
	}
	return nil
}

type OperationVersion struct {
	ProductID uuid.UUID `json:"product_id"`
	Version   int64     `json:"version,string"`
}

type Operation struct {
	ID       uuid.UUID          `json:"id"`
	Type     string             `json:"type"`
	Status   string             `json:"status"`
	PostedAt time.Time          `json:"posted_at"`
	Affected []OperationVersion `json:"affected_inventory_versions"`
}

// AffectedVersions menyusun daftar versi baru dengan urutan tetap.
func AffectedVersions(versions map[uuid.UUID]int64) []OperationVersion {
	ids := make([]uuid.UUID, 0, len(versions))
	for id := range versions {
		ids = append(ids, id)
	}
	sortUUIDs(ids)
	out := make([]OperationVersion, len(ids))
	for i, id := range ids {
		out[i] = OperationVersion{id, versions[id]}
	}
	return out
}

type opItem struct {
	id, productID, unitID uuid.UUID
	quantity              num.Qty
	direction             string
	factor                num.Qty
	value                 *num.Money
	childUnit             *uuid.UUID
	childCount            *int64
}

type posting struct {
	id     uuid.UUID
	kind   string
	reason string
	items  []opItem
	moves  []Movement
	states map[uuid.UUID]*State
}

// post menyimpan dokumen, ledger, saldo dan audit dalam transaksi yang sama.
func (h *handler) post(ctx context.Context, tx pgx.Tx, actor auth.Actor, p posting) (idempotency.Result, error) {
	now := h.d.Clock.Now()
	if _, err := tx.Exec(ctx, `INSERT INTO stock_operations(id,type,actor_id,reason,posted_at) VALUES($1,$2,$3,$4,$5)`,
		p.id, p.kind, actor.UserID, p.reason, now); err != nil {
		return idempotency.Result{}, err
	}
	for _, it := range p.items {
		if _, err := tx.Exec(ctx, `INSERT INTO stock_operation_items(id,operation_id,product_id,product_unit_id,quantity,direction,
			factor_snapshot,value_rp,child_unit_id,child_count_snapshot) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			it.id, p.id, it.productID, it.unitID, it.quantity, it.direction, it.factor, it.value, it.childUnit, it.childCount); err != nil {
			return idempotency.Result{}, err
		}
	}
	versions, err := Save(ctx, tx, "STOCK_OPERATION", p.id, p.states, p.moves)
	if err != nil {
		return idempotency.Result{}, err
	}
	out := Operation{ID: p.id, Type: p.kind, Status: "POSTED", PostedAt: now, Affected: AffectedVersions(versions)}
	if err := audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "inventory." + p.kind, EntityType: "stock_operation",
		EntityID: &p.id, After: out, Reason: p.reason}); err != nil {
		return idempotency.Result{}, err
	}
	return idempotency.Result{Status: http.StatusCreated, Body: out, ResourceID: &p.id}, nil
}

// execute menangani decode, idempotency dan respons untuk semua perintah stok.
func execute[T any](h *handler, c *gin.Context, operation string, validate func(*T) error,
	run func(context.Context, pgx.Tx, auth.Actor, T) (idempotency.Result, error)) {
	var in T
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	actor := auth.From(c)
	request, err := idempotency.FromHTTP(c, actor.UserID, operation, in)
	if err == nil {
		err = validate(&in)
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	status, body, err := idempotency.Run(ctx, h.d.Pool, request, func(tx pgx.Tx) (idempotency.Result, error) {
		return run(ctx, tx, actor, in)
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	idempotency.Write(c, status, body)
}

func checkHeader(reason *string, lines int) error {
	text, err := httpx.Text("reason", *reason, 500)
	if err != nil {
		return err
	}
	*reason = text
	if lines < 1 || lines > maxLines {
		return httpx.Invalid("items", "jumlah baris 1 sampai 100")
	}
	return nil
}

// lockFor mengunci produk milik unit-unit itu dan memeriksa versi yang
// diharapkan; baris produk yang sama harus memakai versi yang sama.
func lockFor(ctx context.Context, tx pgx.Tx, unitIDs []uuid.UUID, expected []int64) (map[uuid.UUID]UnitRow, map[uuid.UUID]*State, error) {
	units, err := ResolveUnits(ctx, tx, unitIDs)
	if err != nil {
		return nil, nil, err
	}
	products := make([]uuid.UUID, len(unitIDs))
	for i, id := range unitIDs {
		products[i] = units[id].ProductID
	}
	states, err := Lock(ctx, tx, products)
	if err != nil {
		return nil, nil, err
	}
	// Baca ulang setelah terkunci: konfigurasi bisa berubah sebelum lock.
	if units, err = ResolveUnits(ctx, tx, unitIDs); err != nil {
		return nil, nil, err
	}
	seen := map[uuid.UUID]int64{}
	for i, id := range unitIDs {
		product := units[id].ProductID
		if previous, ok := seen[product]; ok && previous != expected[i] {
			return nil, nil, httpx.Invalid("expected_inventory_version", "versi harus sama untuk produk yang sama")
		}
		seen[product] = expected[i]
		if states[product].Version != expected[i] {
			return nil, nil, Changed(product)
		}
	}
	return units, states, nil
}

// ---------------------------------------------------------------- Opening

type OpeningItem struct {
	ProductUnitID            uuid.UUID  `json:"product_unit_id"`
	Quantity                 num.Qty    `json:"quantity"`
	AcquisitionCostRp        *num.Money `json:"acquisition_cost_rp"`
	ExpectedInventoryVersion int64      `json:"expected_inventory_version,string"`
}

type OpeningRequest struct {
	Reason string        `json:"reason"`
	Items  []OpeningItem `json:"items"`
}

// @Summary     Stok awal
// @Description Hanya untuk produk yang belum punya mutasi.
// @Tags        inventory
// @Accept      json
// @Produce     json
// @Param       Idempotency-Key header   string         true "Key"
// @Param       body            body     OpeningRequest true "Stok awal"
// @Success     201             {object} object{data=Operation}
// @Failure     409             {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/inventory/openings [post]
func (h *handler) opening(c *gin.Context) {
	execute(h, c, "inventory.opening", func(in *OpeningRequest) error {
		for _, it := range in.Items {
			if it.AcquisitionCostRp == nil {
				return httpx.Invalid("acquisition_cost_rp", "wajib diisi")
			}
		}
		return checkHeader(&in.Reason, len(in.Items))
	}, h.postOpening)
}

func (h *handler) postOpening(ctx context.Context, tx pgx.Tx, actor auth.Actor, in OpeningRequest) (idempotency.Result, error) {
	ids, versions := make([]uuid.UUID, len(in.Items)), make([]int64, len(in.Items))
	for i, it := range in.Items {
		ids[i], versions[i] = it.ProductUnitID, it.ExpectedInventoryVersion
	}
	units, err := ResolveUnits(ctx, tx, ids)
	if err != nil {
		return idempotency.Result{}, err
	}
	// Produk RECIPE tidak boleh diberi stok awal.
	for _, it := range in.Items {
		if units[it.ProductUnitID].InventoryMode == Recipe {
			return idempotency.Result{}, httpx.Unprocessable("RECIPE_PRODUCT", "Produk racikan tidak bisa diberi stok awal.")
		}
	}
	// Larangan opening kedua diperiksa lebih dulu agar kodenya jelas.
	products := make([]uuid.UUID, len(ids))
	for i, id := range ids {
		products[i] = units[id].ProductID
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM products WHERE id=ANY($1) ORDER BY id FOR UPDATE`, products); err != nil {
		return idempotency.Result{}, err
	}
	var used bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM stock_movements WHERE product_id=ANY($1))`, products).Scan(&used); err != nil {
		return idempotency.Result{}, err
	}
	if used {
		return idempotency.Result{}, httpx.Conflict("OPENING_NOT_ALLOWED", "Produk sudah punya mutasi stok.")
	}
	units, states, err := lockFor(ctx, tx, ids, versions)
	if err != nil {
		return idempotency.Result{}, err
	}
	p := posting{id: uuid.New(), kind: "OPENING", reason: in.Reason, states: states}
	for _, it := range in.Items {
		u := units[it.ProductUnitID]
		if !u.Active || !u.ProductActive {
			return idempotency.Result{}, httpx.Invalid("product_unit_id", "produk atau unit nonaktif")
		}
		if err := CheckStep("quantity", it.Quantity, u.Step); err != nil {
			return idempotency.Result{}, err
		}
		s := states[u.ProductID]
		itemID := uuid.New()
		move, err := s.Receive("OPENING", itemID, it.ProductUnitID, it.Quantity, *it.AcquisitionCostRp)
		if err != nil {
			return idempotency.Result{}, err
		}
		p.moves = append(p.moves, move)
		p.items = append(p.items, opItem{id: itemID, productID: u.ProductID, unitID: it.ProductUnitID, quantity: it.Quantity,
			direction: "IN", factor: s.Units[it.ProductUnitID].Factor, value: it.AcquisitionCostRp})
	}
	return h.post(ctx, tx, actor, p)
}

// PostOpening mencatat stok awal di dalam transaksi pemanggil, dengan aturan
// yang sama seperti endpoint tetapi tanpa batas 100 baris.
func PostOpening(ctx context.Context, tx pgx.Tx, d httpx.Deps, actor auth.Actor, in OpeningRequest) (Operation, error) {
	result, err := (&handler{d}).postOpening(ctx, tx, actor, in)
	if err != nil {
		return Operation{}, err
	}
	return result.Body.(Operation), nil
}

// ---------------------------------------------------------------- Adjustment

type AdjustmentItem struct {
	ProductUnitID            uuid.UUID  `json:"product_unit_id"`
	Direction                string     `json:"direction"`
	Quantity                 num.Qty    `json:"quantity"`
	AcquisitionCostRp        *num.Money `json:"acquisition_cost_rp"`
	ExpectedInventoryVersion int64      `json:"expected_inventory_version,string"`
}

type AdjustmentRequest struct {
	Reason string           `json:"reason"`
	Items  []AdjustmentItem `json:"items"`
}

// @Summary     Koreksi stok
// @Description IN wajib nilai perolehan; OUT memakai HPP rata-rata.
// @Tags        inventory
// @Accept      json
// @Produce     json
// @Param       Idempotency-Key header   string            true "Key"
// @Param       body            body     AdjustmentRequest true "Koreksi"
// @Success     201             {object} object{data=Operation}
// @Failure     409             {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/inventory/adjustments [post]
func (h *handler) adjustment(c *gin.Context) {
	execute(h, c, "inventory.adjustment", func(in *AdjustmentRequest) error {
		for _, it := range in.Items {
			switch {
			case it.Direction != "IN" && it.Direction != "OUT":
				return httpx.Invalid("direction", "IN atau OUT")
			case it.Direction == "IN" && it.AcquisitionCostRp == nil:
				return httpx.Invalid("acquisition_cost_rp", "wajib untuk IN")
			case it.Direction == "OUT" && it.AcquisitionCostRp != nil:
				return httpx.Invalid("acquisition_cost_rp", "tidak boleh untuk OUT")
			}
		}
		return checkHeader(&in.Reason, len(in.Items))
	}, func(ctx context.Context, tx pgx.Tx, actor auth.Actor, in AdjustmentRequest) (idempotency.Result, error) {
		ids, versions := make([]uuid.UUID, len(in.Items)), make([]int64, len(in.Items))
		for i, it := range in.Items {
			ids[i], versions[i] = it.ProductUnitID, it.ExpectedInventoryVersion
		}
		units, states, err := lockFor(ctx, tx, ids, versions)
		if err != nil {
			return idempotency.Result{}, err
		}
		// Produk RECIPE tidak boleh disesuaikan secara manual.
		for _, it := range in.Items {
			if units[it.ProductUnitID].InventoryMode == Recipe {
				return idempotency.Result{}, httpx.Unprocessable("RECIPE_PRODUCT", "Produk racikan tidak bisa disesuaikan secara manual.")
			}
		}
		p := posting{id: uuid.New(), kind: "ADJUSTMENT", reason: in.Reason, states: states}
		direction := map[uuid.UUID]string{}
		outs := map[uuid.UUID][]IssueLine{}
		var outProducts []uuid.UUID
		for i, it := range in.Items {
			u := units[it.ProductUnitID]
			if previous := direction[u.ProductID]; previous != "" && previous != it.Direction {
				return idempotency.Result{}, httpx.Invalid("direction", "IN dan OUT produk yang sama harus dipisah")
			}
			direction[u.ProductID] = it.Direction
			if err := CheckStep("quantity", it.Quantity, u.Step); err != nil {
				return idempotency.Result{}, err
			}
			s := states[u.ProductID]
			itemID := uuid.New()
			item := opItem{id: itemID, productID: u.ProductID, unitID: it.ProductUnitID, quantity: it.Quantity,
				direction: it.Direction, factor: s.Units[it.ProductUnitID].Factor, value: it.AcquisitionCostRp}
			p.items = append(p.items, item)
			if it.Direction == "IN" {
				move, err := s.Receive("ADJUSTMENT_IN", itemID, it.ProductUnitID, it.Quantity, *it.AcquisitionCostRp)
				if err != nil {
					return idempotency.Result{}, err
				}
				p.moves = append(p.moves, move)
				continue
			}
			if outs[u.ProductID] == nil {
				outProducts = append(outProducts, u.ProductID)
			}
			outs[u.ProductID] = append(outs[u.ProductID], IssueLine{itemID, it.ProductUnitID, it.Quantity, i + 1})
		}
		for _, productID := range outProducts {
			moves, cogs, err := states[productID].Issue("ADJUSTMENT_OUT", outs[productID])
			if err != nil {
				return idempotency.Result{}, err
			}
			p.moves = append(p.moves, moves...)
			for i := range p.items {
				if cost, ok := cogs[p.items[i].id]; ok {
					p.items[i].value = &cost
				}
			}
		}
		return h.post(ctx, tx, actor, p)
	})
}

// ---------------------------------------------------------------- Unpack

type UnpackRequestStep struct {
	ParentProductUnitID      uuid.UUID `json:"parent_product_unit_id"`
	ParentQuantity           int64     `json:"parent_quantity,string"`
	ChildProductUnitID       uuid.UUID `json:"child_product_unit_id"`
	ExpectedInventoryVersion int64     `json:"expected_inventory_version,string"`
}

type UnpackRequest struct {
	Reason    string              `json:"reason"`
	Confirmed bool                `json:"confirmed"`
	Steps     []UnpackRequestStep `json:"steps"`
}

// @Summary     Buka kemasan
// @Description Langkah dijalankan berurutan. Tidak ada pengemasan ulang.
// @Tags        inventory
// @Accept      json
// @Produce     json
// @Param       Idempotency-Key header   string        true "Key"
// @Param       body            body     UnpackRequest true "Langkah"
// @Success     201             {object} object{data=Operation}
// @Failure     422             {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/inventory/unpacks [post]
func (h *handler) unpack(c *gin.Context) {
	execute(h, c, "inventory.unpack", func(in *UnpackRequest) error {
		if !in.Confirmed {
			return httpx.Invalid("confirmed", "pembukaan kemasan harus dikonfirmasi")
		}
		return checkHeader(&in.Reason, len(in.Steps))
	}, func(ctx context.Context, tx pgx.Tx, actor auth.Actor, in UnpackRequest) (idempotency.Result, error) {
		ids, versions := make([]uuid.UUID, len(in.Steps)), make([]int64, len(in.Steps))
		steps := make([]UnpackStep, len(in.Steps))
		for i, st := range in.Steps {
			ids[i], versions[i] = st.ParentProductUnitID, st.ExpectedInventoryVersion
			steps[i] = UnpackStep{st.ParentProductUnitID, st.ParentQuantity, st.ChildProductUnitID}
		}
		units, states, err := lockFor(ctx, tx, ids, versions)
		if err != nil {
			return idempotency.Result{}, err
		}
		if err := CheckUnpackTargets(ctx, tx, steps); err != nil {
			return idempotency.Result{}, err
		}
		p := posting{id: uuid.New(), kind: "UNPACK", reason: in.Reason, states: states}
		for _, st := range steps {
			productID := units[st.ParentProductUnitID].ProductID
			s := states[productID]
			itemID := uuid.New()
			moves, err := s.Unpack(itemID, st)
			if err != nil {
				return idempotency.Result{}, err
			}
			p.moves = append(p.moves, moves...)
			parent := s.Units[st.ParentProductUnitID]
			child, count := st.ChildProductUnitID, parent.ChildCount
			p.items = append(p.items, opItem{id: itemID, productID: productID, unitID: st.ParentProductUnitID,
				quantity: num.QtyFromInt(st.ParentQuantity), direction: "UNPACK", factor: parent.Factor, childUnit: &child, childCount: &count})
		}
		return h.post(ctx, tx, actor, p)
	})
}

func sortUUIDs(ids []uuid.UUID) {
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
}
