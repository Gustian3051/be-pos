// Package sales mengatur quote, checkout, riwayat dan struk.
package sales

import (
	"bytes"
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/pos/backend/internal/catalog"
	"github.com/pos/backend/internal/compliance"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
	"github.com/pos/backend/internal/settings"
)

const maxLines = 100

type CartLine struct {
	ProductUnitID uuid.UUID `json:"product_unit_id"`
	Quantity      num.Qty   `json:"quantity"`
}

// pricedLine adalah baris keranjang yang sudah divalidasi dan dihitung server.
type pricedLine struct {
	CartLine
	unit  catalog.Unit
	base  num.Qty
	total num.Money
}

func notSellable(i int) error {
	return httpx.Unprocessable("UNIT_NOT_SELLABLE", "Unit tidak dapat dijual.",
		httpx.Detail{Field: fmt.Sprintf("items[%d].product_unit_id", i), Reason: "tidak dapat dijual"})
}

func checkCartShape(lines []CartLine) error {
	if len(lines) < 1 || len(lines) > maxLines {
		return httpx.Invalid("items", "jumlah baris 1 sampai 100")
	}
	seen := map[uuid.UUID]bool{}
	for i, l := range lines {
		if seen[l.ProductUnitID] {
			return httpx.Invalid(fmt.Sprintf("items[%d].product_unit_id", i), "gabungkan baris dengan unit yang sama")
		}
		seen[l.ProductUnitID] = true
		if !l.Quantity.IsPositive() {
			return httpx.Invalid(fmt.Sprintf("items[%d].quantity", i), "harus lebih dari 0")
		}
	}
	return nil
}

func unitIDs(lines []CartLine) []uuid.UUID {
	ids := make([]uuid.UUID, len(lines))
	for i, l := range lines {
		ids[i] = l.ProductUnitID
	}
	return ids
}

// productsOf mengembalikan pemilik tiap unit; unit asing ditolak.
func productsOf(lines []CartLine, units map[uuid.UUID]catalog.Unit) ([]uuid.UUID, error) {
	out := make([]uuid.UUID, 0, len(lines))
	for i, l := range lines {
		u, ok := units[l.ProductUnitID]
		if !ok {
			return nil, notSellable(i)
		}
		out = append(out, u.ProductID)
	}
	return out, nil
}

// price memeriksa kepatuhan dan kelayakan jual lalu menghitung total.
func price(policy settings.Policy, lines []CartLine, units map[uuid.UUID]catalog.Unit) (priced []pricedLine, total num.Money, confirm bool, err error) {
	restricted := make([]compliance.SaleUnit, len(lines))
	for i, l := range lines {
		u := units[l.ProductUnitID]
		restricted[i] = compliance.SaleUnit{Class: u.Class, PackagingCode: u.PackagingCode}
	}
	if confirm, err = compliance.CheckUnits(policy, restricted); err != nil {
		return nil, 0, confirm, err
	}
	for i, l := range lines {
		u := units[l.ProductUnitID]
		if !u.ProductActive || !u.Active || !u.Sellable || u.PriceRp == nil {
			return nil, 0, confirm, notSellable(i)
		}
		field := fmt.Sprintf("items[%d].quantity", i)
		if err := inventory.CheckStep(field, l.Quantity, u.Step); err != nil {
			return nil, 0, confirm, err
		}
		lineTotal, err := num.LineTotal(l.Quantity, *u.PriceRp)
		if err != nil {
			return nil, 0, confirm, httpx.Invalid(field, "total baris di luar batas")
		}
		if lineTotal <= 0 {
			return nil, 0, confirm, httpx.Invalid(field, "total baris menjadi Rp0")
		}
		if total, err = num.AddMoney(total, lineTotal); err != nil {
			return nil, 0, confirm, httpx.Invalid("items", "total di luar batas")
		}
		priced = append(priced, pricedLine{CartLine: l, unit: u, base: num.Qty{Decimal: l.Quantity.Mul(u.Factor.Decimal)}, total: lineTotal})
	}
	return priced, total, confirm, nil
}

// productDemand mengelompokkan permintaan per produk, urut UUID.
func productDemand(lines []pricedLine) ([]uuid.UUID, map[uuid.UUID]map[uuid.UUID]num.Qty) {
	demand := map[uuid.UUID]map[uuid.UUID]num.Qty{}
	var order []uuid.UUID
	for _, l := range lines {
		id := l.unit.ProductID
		if demand[id] == nil {
			demand[id] = map[uuid.UUID]num.Qty{}
			order = append(order, id)
		}
		demand[id][l.ProductUnitID] = l.Quantity
	}
	slices.SortFunc(order, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return order, demand
}

func badPlan(reason string) error {
	return httpx.Unprocessable("INVALID_UNPACK_PLAN", "Rencana pembukaan kemasan tidak valid.", httpx.Detail{Field: "unpack_plan", Reason: reason})
}

// splitPlan membagi langkah ke produk pemiliknya, urutan langkah dipertahankan.
func splitPlan(plan []inventory.UnpackStep, order []uuid.UUID, states map[uuid.UUID]*inventory.State) (map[uuid.UUID][]inventory.UnpackStep, error) {
	out := map[uuid.UUID][]inventory.UnpackStep{}
	for _, step := range plan {
		found := false
		for _, id := range order {
			if _, ok := states[id].Units[step.ParentProductUnitID]; ok {
				out[id] = append(out[id], step)
				found = true
				break
			}
		}
		if !found {
			return nil, badPlan("langkah bukan milik produk di keranjang")
		}
	}
	return out, nil
}

// resolvePlan mengembalikan rencana yang disarankan, atau memvalidasi rencana
// operator. Server tidak pernah mengganti rencana yang sudah disetujui.
func resolvePlan(ctx context.Context, q db.Querier, lines []pricedLine, states map[uuid.UUID]*inventory.State,
	chosen []inventory.UnpackStep) ([]inventory.UnpackStep, error) {
	order, demand := productDemand(lines)
	plan := []inventory.UnpackStep{}
	if chosen == nil {
		for _, id := range order {
			steps, err := states[id].PlanUnpack(demand[id])
			if err != nil {
				return nil, err
			}
			plan = append(plan, steps...)
		}
	} else {
		split, err := splitPlan(chosen, order, states)
		if err != nil {
			return nil, err
		}
		for _, id := range order {
			if err := states[id].ValidatePlan(demand[id], split[id]); err != nil {
				// Bila memang tidak ada kemasan, itu yang dilaporkan.
				if _, planErr := states[id].PlanUnpack(demand[id]); planErr != nil {
					return nil, planErr
				}
				return nil, err
			}
		}
		plan = append(plan, chosen...)
	}
	return plan, inventory.CheckUnpackTargets(ctx, q, plan)
}
