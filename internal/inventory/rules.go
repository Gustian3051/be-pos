package inventory

import (
	"bytes"
	"slices"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

// maxQty adalah batas eksklusif numeric(20,6).
var maxQty = decimal.New(1, 14)

func (s *State) detail(reason string) httpx.Detail {
	return httpx.Detail{Field: "product_id:" + s.ProductID.String(), Reason: reason}
}

func (s *State) insufficient() error {
	return httpx.Conflict("INSUFFICIENT_STOCK", "Stok tidak mencukupi.", s.detail("stok kurang"))
}

func (s *State) unavailable() error {
	return httpx.Conflict("PACKAGE_UNAVAILABLE", "Kemasan fisik yang diminta tidak tersedia.", s.detail("kemasan tidak tersedia"))
}

// baseQuantity memvalidasi kuantitas pada satu unit dan mengubahnya ke dasar.
func (s *State) baseQuantity(unitID uuid.UUID, q num.Qty) (decimal.Decimal, error) {
	u, ok := s.Units[unitID]
	if !ok {
		return decimal.Zero, httpx.Invalid("product_unit_id", "unit bukan milik produk ini")
	}
	if !q.IsPositive() {
		return decimal.Zero, httpx.Invalid("quantity", "harus lebih dari 0")
	}
	if s.Mode == Packaged && !q.IsInteger() {
		return decimal.Zero, httpx.Invalid("quantity", "kemasan harus bilangan bulat")
	}
	base := q.Mul(u.Factor.Decimal)
	if !base.Equal(base.Truncate(6)) || !base.LessThan(maxQty) {
		return decimal.Zero, httpx.Invalid("quantity", "hasil konversi di luar batas atau lebih dari 6 desimal")
	}
	return base, nil
}

func (s *State) movement(kind string, itemID, unitID uuid.UUID, base decimal.Decimal, bucket int64, value int64) Movement {
	m := Movement{ProductID: s.ProductID, ProductUnitID: unitID, SourceItemID: itemID, Kind: kind,
		BaseDelta: base, ValueDelta: value, QtyAfter: s.BaseQty, ValueAfter: s.Value}
	if s.Mode == Packaged {
		m.BucketDelta = &bucket
	}
	return m
}

// Receive menambah stok dengan nilai perolehannya.
func (s *State) Receive(kind string, itemID, unitID uuid.UUID, q num.Qty, cost num.Money) (Movement, error) {
	base, err := s.baseQuantity(unitID, q)
	if err != nil {
		return Movement{}, err
	}
	total := s.BaseQty.Add(base)
	if !total.LessThan(maxQty) {
		return Movement{}, httpx.Invalid("quantity", "saldo melebihi batas")
	}
	value, err := num.AddMoney(s.Value, cost)
	if err != nil || cost < 0 {
		return Movement{}, httpx.Invalid("acquisition_cost_rp", "nilai di luar batas")
	}
	s.BaseQty, s.Value = num.Qty{Decimal: total}, value
	var packs int64
	if s.Mode == Packaged {
		packs = q.IntPart()
		s.Buckets[unitID] += packs
	}
	return s.movement(kind, itemID, unitID, base, packs, int64(cost)), nil
}

// Revalue mengubah nilai persediaan tanpa memindahkan barang.
func (s *State) Revalue(kind string, itemID, unitID uuid.UUID, delta num.Money) (Movement, error) {
	value, err := num.AddMoney(s.Value, delta)
	if err != nil || value < 0 || (s.BaseQty.IsZero() && value != 0) {
		return Movement{}, httpx.Invalid("new_cost_rp", "nilai persediaan di luar batas")
	}
	s.Value = value
	return s.movement(kind, itemID, unitID, decimal.Zero, 0, int64(delta)), nil
}

// Issue mengeluarkan beberapa baris dalam satu dokumen. COGS dialokasikan
// kumulatif menurut (product_unit, nomor baris) sehingga jumlahnya tepat.
func (s *State) Issue(kind string, lines []IssueLine) ([]Movement, map[uuid.UUID]num.Money, error) {
	type item struct {
		IssueLine
		base decimal.Decimal
	}
	items := make([]item, len(lines))
	total := decimal.Zero
	packs := map[uuid.UUID]int64{}
	for i, l := range lines {
		base, err := s.baseQuantity(l.ProductUnitID, l.Quantity)
		if err != nil {
			return nil, nil, err
		}
		items[i] = item{l, base}
		total = total.Add(base)
		if s.Mode == Packaged {
			packs[l.ProductUnitID] += l.Quantity.IntPart()
		}
	}
	if total.GreaterThan(s.BaseQty.Decimal) {
		return nil, nil, s.insufficient()
	}
	for unit, n := range packs {
		if s.Buckets[unit] < n {
			return nil, nil, s.unavailable()
		}
	}
	slices.SortFunc(items, func(a, b item) int {
		if c := bytes.Compare(a.ProductUnitID[:], b.ProductUnitID[:]); c != 0 {
			return c
		}
		return a.LineNo - b.LineNo
	})
	quantity, value := s.BaseQty.Decimal, decimal.NewFromInt(int64(s.Value))
	cumulative, allocated := decimal.Zero, decimal.Zero
	moves := make([]Movement, 0, len(items))
	cogs := make(map[uuid.UUID]num.Money, len(items))
	for _, it := range items {
		cumulative = cumulative.Add(it.base)
		upTo := value.Mul(cumulative).DivRound(quantity, 0)
		cost := num.Money(upTo.Sub(allocated).IntPart())
		allocated = upTo
		s.BaseQty = num.Qty{Decimal: s.BaseQty.Sub(it.base)}
		s.Value -= cost
		var bucket int64
		if s.Mode == Packaged {
			bucket = -it.Quantity.IntPart()
			s.Buckets[it.ProductUnitID] += bucket
		}
		moves = append(moves, s.movement(kind, it.SourceItemID, it.ProductUnitID, it.base.Neg(), bucket, -int64(cost)))
		cogs[it.SourceItemID] = cost
	}
	return moves, cogs, nil
}
