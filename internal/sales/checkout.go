package sales

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/cashier"
	"github.com/pos/backend/internal/catalog"
	"github.com/pos/backend/internal/compliance"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/payments"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/idempotency"
	"github.com/pos/backend/internal/platform/num"
	"github.com/pos/backend/internal/settings"
)

// expandRecipeLines loads recipes for all RECIPE products in cart and collects
// ingredient product IDs that must be included in the inventory lock set.
func expandRecipeLines(ctx context.Context, q db.Querier, cart []CartLine, units map[uuid.UUID]catalog.Unit) (
	ingredientProductIDs []uuid.UUID,
	recipes map[uuid.UUID][]catalog.RecipeLine,
	ingredientUnits map[uuid.UUID]catalog.Unit,
	err error,
) {
	recipes = map[uuid.UUID][]catalog.RecipeLine{}
	var allIngUnitIDs []uuid.UUID
	for _, l := range cart {
		u := units[l.ProductUnitID]
		if u.InventoryMode != inventory.Recipe {
			continue
		}
		if _, already := recipes[u.ProductID]; already {
			continue
		}
		rls, loadErr := catalog.LoadRecipe(ctx, q, u.ProductID)
		if loadErr != nil {
			return nil, nil, nil, loadErr
		}
		recipes[u.ProductID] = rls
		for _, rl := range rls {
			allIngUnitIDs = append(allIngUnitIDs, rl.IngredientProductUnitID)
		}
	}
	if len(allIngUnitIDs) == 0 {
		return nil, recipes, map[uuid.UUID]catalog.Unit{}, nil
	}
	ingredientUnits, err = catalog.UnitsByID(ctx, q, allIngUnitIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	seen := map[uuid.UUID]bool{}
	for _, u := range ingredientUnits {
		if !seen[u.ProductID] {
			seen[u.ProductID] = true
			ingredientProductIDs = append(ingredientProductIDs, u.ProductID)
		}
	}
	return ingredientProductIDs, recipes, ingredientUnits, nil
}

type CheckoutItem struct {
	ProductUnitID            uuid.UUID  `json:"product_unit_id"`
	Quantity                 num.Qty    `json:"quantity"`
	ExpectedUnitPriceRp      *num.Money `json:"expected_unit_price_rp"`
	ExpectedPriceVersion     int64      `json:"expected_price_version,string"`
	ExpectedInventoryVersion int64      `json:"expected_inventory_version,string"`
}

// CheckoutRequest: nilai "expected" hanya asersi; server menghitung ulang.
type CheckoutRequest struct {
	CashierSessionID      uuid.UUID              `json:"cashier_session_id"`
	Items                 []CheckoutItem         `json:"items"`
	UnpackPlan            []inventory.UnpackStep `json:"unpack_plan"`
	UnpackConfirmed       bool                   `json:"unpack_confirmed"`
	ExpectedTotalRp       *num.Money             `json:"expected_total_rp"`
	ExpectedPolicyVersion int64                  `json:"expected_policy_version,string"`
	EligibilityConfirmed  *bool                  `json:"eligibility_confirmed"`
	Payments              []payments.Input       `json:"payments"`
}

func (in CheckoutRequest) cart() []CartLine {
	out := make([]CartLine, len(in.Items))
	for i, it := range in.Items {
		out[i] = CartLine{it.ProductUnitID, it.Quantity}
	}
	return out
}

type SalePayment struct {
	Method            string     `json:"method"`
	AmountRp          num.Money  `json:"amount_rp"`
	TenderedRp        *num.Money `json:"tendered_rp,omitempty"`
	ChangeRp          *num.Money `json:"change_rp,omitempty"`
	ExternalReference *string    `json:"external_reference,omitempty"`
	Verification      string     `json:"verification"`
}

// CheckoutResult tidak pernah memuat HPP.
type CheckoutResult struct {
	ID          uuid.UUID                    `json:"id"`
	Number      string                       `json:"number"`
	Status      string                       `json:"status"`
	TotalRp     num.Money                    `json:"total_rp"`
	Payments    []SalePayment                `json:"payments"`
	Affected    []inventory.OperationVersion `json:"affected_inventory_versions"`
	PostedAt    time.Time                    `json:"posted_at"`
	ReceiptPath string                       `json:"receipt_path"`
}

func priceChanged(field string) error {
	return httpx.Conflict("PRICE_CHANGED", "Harga produk berubah. Perbarui keranjang.", httpx.Detail{Field: field, Reason: "stale"})
}

// checkout menjalankan seluruh penjualan dalam satu transaksi, dengan urutan
// lock: shift, kebijakan toko, produk, stok, bucket.
func (h *handler) checkout(ctx context.Context, tx pgx.Tx, actor auth.Actor, in CheckoutRequest) (CheckoutResult, error) {
	var out CheckoutResult
	if _, err := cashier.LockOpenSession(ctx, tx, in.CashierSessionID, actor.UserID); err != nil {
		return out, err
	}
	policy, err := settings.LockPolicy(ctx, tx, false)
	if err != nil {
		return out, err
	}
	cart := in.cart()
	units, err := catalog.UnitsByID(ctx, tx, unitIDs(cart))
	if err != nil {
		return out, err
	}
	// Expand recipe lines before locking; collects ingredient product IDs.
	ingredientProductIDs, recipes, ingredientUnits, err := expandRecipeLines(ctx, tx, cart, units)
	if err != nil {
		return out, err
	}
	// Build the lock set: non-RECIPE product IDs + all ingredient product IDs, sorted by UUID
	// to prevent deadlocks. RECIPE products have no inventory row and are not locked.
	lockSet := map[uuid.UUID]bool{}
	for _, l := range cart {
		u := units[l.ProductUnitID]
		if u.ProductID != uuid.Nil && u.InventoryMode != inventory.Recipe {
			lockSet[u.ProductID] = true
		}
	}
	for _, id := range ingredientProductIDs {
		lockSet[id] = true
	}
	lockIDs := make([]uuid.UUID, 0, len(lockSet))
	for id := range lockSet {
		lockIDs = append(lockIDs, id)
	}
	slices.SortFunc(lockIDs, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	states, err := inventory.Lock(ctx, tx, lockIDs)
	if err != nil {
		return out, err
	}
	// Harga dan flag dibaca ulang setelah produk terkunci.
	if units, err = catalog.UnitsByID(ctx, tx, unitIDs(cart)); err != nil {
		return out, err
	}
	lines, total, _, err := price(policy, cart, units)
	if err != nil {
		return out, err
	}
	for i, l := range lines {
		expected := in.Items[i]
		if expected.ExpectedUnitPriceRp == nil || *expected.ExpectedUnitPriceRp != *l.unit.PriceRp ||
			expected.ExpectedPriceVersion != l.unit.PriceVersion {
			return out, priceChanged(fmt.Sprintf("items[%d].expected_price_version", i))
		}
		// RECIPE products have no inventory row; version is always 0 — skip the check.
		if l.unit.InventoryMode == inventory.Recipe {
			continue
		}
		if states[l.unit.ProductID].Version != expected.ExpectedInventoryVersion {
			return out, inventory.Changed(l.unit.ProductID)
		}
	}
	if in.ExpectedTotalRp == nil || *in.ExpectedTotalRp != total {
		return out, priceChanged("expected_total_rp")
	}
	restricted := make([]compliance.SaleUnit, len(lines))
	for i, l := range lines {
		restricted[i] = compliance.SaleUnit{Class: l.unit.Class, PackagingCode: l.unit.PackagingCode}
	}
	if err := compliance.CheckSale(policy, restricted, in.EligibilityConfirmed); err != nil {
		return out, err
	}
	if in.ExpectedPolicyVersion != policy.PolicyVersion {
		return out, httpx.Conflict("POLICY_CHANGED", "Kebijakan toko berubah. Perbarui keranjang.")
	}
	required, err := compliance.CheckUnits(policy, restricted)
	if err != nil {
		return out, err
	}
	paid, err := payments.ValidateSale(total, in.Payments)
	if err != nil {
		return out, err
	}

	chosen := in.UnpackPlan
	if chosen == nil {
		chosen = []inventory.UnpackStep{}
	}
	if len(chosen) > 0 && !in.UnpackConfirmed {
		return out, badPlan("pembukaan kemasan harus dikonfirmasi")
	}
	// RECIPE products have no inventory; exclude them from unpack plan and issue loop.
	var nonRecipeLines []pricedLine
	for _, l := range lines {
		if l.unit.InventoryMode != inventory.Recipe {
			nonRecipeLines = append(nonRecipeLines, l)
		}
	}
	plan, err := resolvePlan(ctx, tx, nonRecipeLines, states, chosen)
	if err != nil {
		return out, err
	}

	saleID, now := uuid.New(), h.d.Clock.Now()
	nonRecipeOrder, _ := productDemand(nonRecipeLines)
	split, err := splitPlan(plan, nonRecipeOrder, states)
	if err != nil {
		return out, err
	}
	var moves []inventory.Movement
	itemIDs := make([]uuid.UUID, len(lines))
	for i := range itemIDs {
		itemIDs[i] = uuid.New()
	}
	cogs := map[uuid.UUID]num.Money{}
	// Process non-RECIPE products (original logic).
	for _, productID := range nonRecipeOrder {
		state := states[productID]
		for _, step := range split[productID] {
			unpacked, err := state.Unpack(uuid.New(), step)
			if err != nil {
				return out, err
			}
			moves = append(moves, unpacked...)
		}
		var issue []inventory.IssueLine
		for i, l := range lines {
			if l.unit.ProductID == productID {
				issue = append(issue, inventory.IssueLine{SourceItemID: itemIDs[i], ProductUnitID: l.ProductUnitID, Quantity: l.Quantity, LineNo: i + 1})
			}
		}
		issued, costs, err := state.Issue("SALE", issue)
		if err != nil {
			return out, err
		}
		moves = append(moves, issued...)
		for id, cost := range costs {
			existing := cogs[id]
			newCost, addErr := num.AddMoney(existing, cost)
			if addErr != nil {
				return out, addErr
			}
			cogs[id] = newCost
		}
	}
	// Process RECIPE products — issue ingredients instead of the product itself.
	for i, l := range lines {
		if l.unit.InventoryMode != inventory.Recipe {
			continue
		}
		recipeLines := recipes[l.unit.ProductID]
		ingByProduct := map[uuid.UUID][]inventory.IssueLine{}
		var ingProductOrder []uuid.UUID
		for j, rl := range recipeLines {
			ingUnit, ok := ingredientUnits[rl.IngredientProductUnitID]
			if !ok {
				continue
			}
			ingProductID := ingUnit.ProductID
			if ingByProduct[ingProductID] == nil {
				ingProductOrder = append(ingProductOrder, ingProductID)
			}
			// Scale: ingredient qty in ingredient's unit = l.base * rl.QtyPerBaseUnit.
			// Issue handles base conversion (multiplies by Factor) internally.
			issueQty := l.base.Decimal.Mul(rl.QtyPerBaseUnit.Decimal)
			ingByProduct[ingProductID] = append(ingByProduct[ingProductID], inventory.IssueLine{
				SourceItemID:  itemIDs[i],
				ProductUnitID: rl.IngredientProductUnitID,
				Quantity:      num.Qty{Decimal: issueQty},
				LineNo:        j + 1,
			})
		}
		slices.SortFunc(ingProductOrder, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		for _, ingProductID := range ingProductOrder {
			state := states[ingProductID]
			issued, costs, err := state.Issue("SALE", ingByProduct[ingProductID])
			if err != nil {
				return out, err
			}
			moves = append(moves, issued...)
			for id, cost := range costs {
				existing := cogs[id]
				newCost, addErr := num.AddMoney(existing, cost)
				if addErr != nil {
					return out, addErr
				}
				cogs[id] = newCost
			}
		}
	}

	var totalCOGS num.Money
	for _, cost := range cogs {
		if totalCOGS, err = num.AddMoney(totalCOGS, cost); err != nil {
			return out, err
		}
	}
	// Semua pekerjaan berat diselesaikan sebelum nomor diambil: penghitungnya
	// mengunci seluruh kasir usaha ini sampai commit. Karena itu stok ditulis
	// dulu, dan pemeriksaan tertundanya dijalankan sekarang, bukan saat commit.
	versions, err := inventory.Save(ctx, tx, "SALE", saleID, states, moves)
	if err != nil {
		return out, err
	}
	if _, err := tx.Exec(ctx, `SET CONSTRAINTS inventories_buckets_match, inventory_buckets_match IMMEDIATE`); err != nil {
		return out, err
	}
	var sequence int64
	if err := tx.QueryRow(ctx, `SELECT next_number('sale')`).Scan(&sequence); err != nil {
		return out, err
	}
	number := fmt.Sprintf("SL-%06d", sequence)
	var confirmed *bool
	if required {
		confirmed = in.EligibilityConfirmed
	}
	batch := &pgx.Batch{}
	batch.Queue(`INSERT INTO sales(id,number,cashier_session_id,cashier_id,store_name_snapshot,store_address_snapshot,
		cashier_name_snapshot,status,total_rp,cogs_rp,posted_at,policy_version,eligibility_confirmed)
		VALUES($1,$2,$3,$4,$5,$6,$7,'POSTED',$8,$9,$10,$11,$12)`,
		saleID, number, in.CashierSessionID, actor.UserID, policy.StoreName, policy.Address, actor.DisplayName,
		total, totalCOGS, now, policy.PolicyVersion, confirmed)
	for i, l := range lines {
		batch.Queue(`INSERT INTO sale_items(id,sale_id,line_no,product_id,product_unit_id,sku_snapshot,product_name_snapshot,
			unit_name_snapshot,factor_snapshot,quantity,base_qty,unit_price_rp,price_version,line_total_rp,cogs_rp)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
			itemIDs[i], saleID, i+1, l.unit.ProductID, l.ProductUnitID, l.unit.SKU, l.unit.ProductName, l.unit.UnitName,
			l.unit.Factor, l.Quantity, l.base, *l.unit.PriceRp, l.unit.PriceVersion, l.total, cogs[itemIDs[i]])
	}
	out = CheckoutResult{ID: saleID, Number: number, Status: "POSTED", TotalRp: total, PostedAt: now,
		ReceiptPath: "/api/v1/sales/" + saleID.String() + "/receipt"}
	var cashIn []cashier.Movement
	for _, p := range paid {
		paymentID := uuid.New()
		batch.Queue(`INSERT INTO sale_payments(id,sale_id,method,amount_rp,tendered_rp,change_rp,external_reference,verification,recorded_at)
			VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),$8,$9)`,
			paymentID, saleID, p.Method, p.Amount, p.Tendered, p.Change, p.ExternalReference, p.Verification, now)
		view := SalePayment{Method: p.Method, AmountRp: p.Amount, TenderedRp: p.Tendered, ChangeRp: p.Change, Verification: p.Verification}
		if p.ExternalReference != "" {
			reference := p.ExternalReference
			view.ExternalReference = &reference
		}
		out.Payments = append(out.Payments, view)
		if p.Method == "CASH" {
			cashIn = append(cashIn, cashier.Movement{SessionID: in.CashierSessionID, SourceID: paymentID, ActorID: actor.UserID,
				Direction: "IN", SourceType: "SALE_PAYMENT", Amount: p.Amount})
		}
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return out, err
	}
	out.Affected = inventory.AffectedVersions(versions)
	for _, m := range cashIn {
		if err := cashier.Record(ctx, tx, m); err != nil {
			return out, err
		}
	}
	return out, audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "sale.post", EntityType: "sale", EntityID: &saleID,
		After: map[string]any{"number": number, "total_rp": total, "cashier_session_id": in.CashierSessionID}})
}

// @Summary     Checkout
// @Description Atomik dan idempoten. Ulangi dengan key dan body yang sama bila hasilnya tidak diketahui.
// @Tags        sales
// @Accept      json
// @Produce     json
// @Param       Idempotency-Key header   string          true "Key"
// @Param       body            body     CheckoutRequest true "Penjualan"
// @Success     201             {object} object{data=CheckoutResult}
// @Failure     409             {object} httpx.ErrorEnvelope
// @Failure     422             {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/sales [post]
func (h *handler) postSale(c *gin.Context) {
	var in CheckoutRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	actor := auth.From(c)
	request, err := idempotency.FromHTTP(c, actor.UserID, "sale.post", in)
	if err == nil {
		err = checkCartShape(in.cart())
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	status, body, err := idempotency.Run(ctx, h.d.Pool, request, func(tx pgx.Tx) (idempotency.Result, error) {
		out, err := h.checkout(ctx, tx, actor, in)
		if err != nil {
			return idempotency.Result{}, err
		}
		return idempotency.Result{Status: http.StatusCreated, Body: out, ResourceID: &out.ID}, nil
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	idempotency.Write(c, status, body)
}
