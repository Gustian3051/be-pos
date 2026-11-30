package inventory

import (
	"bytes"
	"cmp"
	"slices"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

const maxPlanSteps = 200

func invalidPlan(reason string) error {
	return httpx.Unprocessable("INVALID_UNPACK_PLAN", "Rencana pembukaan kemasan tidak valid.", httpx.Detail{Reason: reason})
}

// Unpack membuka kemasan parent menjadi isinya. Jumlah dasar dan nilai tetap.
func (s *State) Unpack(itemID uuid.UUID, st UnpackStep) ([]Movement, error) {
	parent, ok := s.Units[st.ParentProductUnitID]
	switch {
	case s.Mode != Packaged:
		return nil, invalidPlan("produk curah tidak punya kemasan")
	case !ok || parent.ParentOf == nil || *parent.ParentOf != st.ChildProductUnitID:
		return nil, invalidPlan("pasangan kemasan tidak dikenal")
	case st.ParentQuantity < 1:
		return nil, invalidPlan("jumlah harus minimal 1")
	case s.Buckets[st.ParentProductUnitID] < st.ParentQuantity:
		return nil, invalidPlan("kemasan yang akan dibuka tidak tersedia")
	}
	produced := st.ParentQuantity * parent.ChildCount
	s.Buckets[st.ParentProductUnitID] -= st.ParentQuantity
	s.Buckets[st.ChildProductUnitID] += produced
	return []Movement{
		s.movement("UNPACK_OUT", itemID, st.ParentProductUnitID, decimal.Zero, -st.ParentQuantity, 0),
		s.movement("UNPACK_IN", itemID, st.ChildProductUnitID, decimal.Zero, produced, 0),
	}, nil
}

// sortedDemand: faktor terbesar dulu, seri menurut ID.
func (s *State) sortedDemand(demand map[uuid.UUID]num.Qty) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(demand))
	for id := range demand {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int {
		return cmp.Or(s.Units[b].Factor.Cmp(s.Units[a].Factor.Decimal), bytes.Compare(a[:], b[:]))
	})
	return ids
}

// checkDemand memastikan total kebutuhan dasar tersedia dan kuantitas sah.
func (s *State) checkDemand(demand map[uuid.UUID]num.Qty) error {
	total := decimal.Zero
	for unit, q := range demand {
		base, err := s.baseQuantity(unit, q)
		if err != nil {
			return err
		}
		total = total.Add(base)
	}
	if total.GreaterThan(s.BaseQty.Decimal) {
		return s.insufficient()
	}
	return nil
}

// ancestor mencari kemasan ber-stok terkecil yang dapat dibuka sampai target,
// lalu mengembalikan rantainya dari kemasan itu ke bawah.
func (s *State) ancestor(target uuid.UUID) []uuid.UUID {
	var best []uuid.UUID
	for id := range s.Units {
		if id == target || s.Buckets[id] == 0 {
			continue
		}
		chain := []uuid.UUID{id}
		for u := s.Units[id]; u.ParentOf != nil && len(chain) <= len(s.Units); u = s.Units[*u.ParentOf] {
			chain = append(chain, *u.ParentOf)
			if *u.ParentOf != target {
				continue
			}
			if best == nil || cmp.Or(s.Units[id].Factor.Cmp(s.Units[best[0]].Factor.Decimal), bytes.Compare(id[:], best[0][:])) < 0 {
				best = chain
			}
			break
		}
	}
	return best
}

// PlanUnpack menyusun rencana deterministik: permintaan kemasan besar dipenuhi
// dulu, kekurangan unit kecil diambil dari kemasan sumber terkecil.
func (s *State) PlanUnpack(demand map[uuid.UUID]num.Qty) ([]UnpackStep, error) {
	plan := []UnpackStep{}
	if err := s.checkDemand(demand); err != nil {
		return nil, err
	}
	if s.Mode != Packaged {
		return plan, nil
	}
	sim := s.clone()
	for _, unit := range sim.sortedDemand(demand) {
		need := demand[unit].IntPart()
		for {
			take := min(need, sim.Buckets[unit])
			sim.Buckets[unit] -= take
			need -= take
			if need == 0 {
				break
			}
			chain := sim.ancestor(unit)
			if chain == nil || len(plan) > maxPlanSteps {
				return nil, s.unavailable()
			}
			for i := 0; i+1 < len(chain); i++ {
				parent, child := chain[i], chain[i+1]
				// Jumlah parent minimum untuk menutup sisa kebutuhan.
				wanted := decimal.NewFromInt(need).Mul(sim.Units[unit].Factor.Decimal).
					Div(sim.Units[parent].Factor.Decimal).Ceil().IntPart()
				count := min(wanted, sim.Buckets[parent])
				step := UnpackStep{parent, count, child}
				if _, err := sim.Unpack(uuid.Nil, step); err != nil {
					return nil, s.unavailable()
				}
				if n := len(plan); n > 0 && plan[n-1].ParentProductUnitID == parent && plan[n-1].ChildProductUnitID == child {
					plan[n-1].ParentQuantity += count
				} else {
					plan = append(plan, step)
				}
			}
		}
	}
	return plan, nil
}

// feasible menjalankan rencana pada salinan lalu memeriksa permintaan.
func (s *State) feasible(demand map[uuid.UUID]num.Qty, plan []UnpackStep) error {
	sim := s.clone()
	for _, step := range plan {
		if step.ParentQuantity == 0 {
			continue
		}
		if _, err := sim.Unpack(uuid.Nil, step); err != nil {
			return err
		}
	}
	for unit, q := range demand {
		if sim.Buckets[unit] < q.IntPart() {
			return invalidPlan("rencana tidak memenuhi permintaan")
		}
	}
	return nil
}

// ValidatePlan memastikan rencana memenuhi permintaan tanpa pembukaan percuma.
func (s *State) ValidatePlan(demand map[uuid.UUID]num.Qty, plan []UnpackStep) error {
	if err := s.checkDemand(demand); err != nil {
		return err
	}
	if len(plan) > maxPlanSteps {
		return invalidPlan("terlalu banyak langkah")
	}
	if s.Mode != Packaged {
		if len(plan) > 0 {
			return invalidPlan("produk curah tidak punya kemasan")
		}
		return nil
	}
	for _, step := range plan {
		if step.ParentQuantity < 1 {
			return invalidPlan("jumlah harus minimal 1")
		}
	}
	if err := s.feasible(demand, plan); err != nil {
		return err
	}
	for i := range plan {
		fewer := slices.Clone(plan)
		fewer[i].ParentQuantity--
		if s.feasible(demand, fewer) == nil {
			return invalidPlan("ada pembukaan yang tidak diperlukan")
		}
	}
	return nil
}
