package catalog

import (
	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

type UnitSpec struct {
	ProductUnitID uuid.UUID
	UnitID        uuid.UUID
	Factor        num.Qty
	Step          num.Qty
	Dimension     string
}

// EdgeSpec: satu parent berisi ChildCount child (keduanya id unit master).
type EdgeSpec struct {
	ParentUnitID uuid.UUID
	ChildUnitID  uuid.UUID
	ChildCount   int64
}

const maxUnits = 20

// ValidateGraph memeriksa BR-02 dan BR-04. Karena child_count > 1, faktor selalu
// mengecil menuju child sehingga siklus tidak mungkin lolos.
func ValidateGraph(mode string, baseUnitID uuid.UUID, units []UnitSpec, edges []EdgeSpec) error {
	invalid := func(reason string) error { return httpx.Invalid("units", reason) }
	if mode != "POOL" && mode != "PACKAGED" && mode != "RECIPE" {
		return httpx.Invalid("inventory_mode", "POOL, PACKAGED atau RECIPE")
	}
	if len(units) < 1 || len(units) > maxUnits {
		return invalid("jumlah unit 1 sampai 20")
	}
	byID := make(map[uuid.UUID]UnitSpec, len(units))
	for _, u := range units {
		if _, dup := byID[u.UnitID]; dup {
			return invalid("unit yang sama dipakai dua kali")
		}
		byID[u.UnitID] = u
	}
	base, ok := byID[baseUnitID]
	if !ok {
		return invalid("unit dasar harus ada di daftar unit")
	}
	if !base.Factor.Equal(decimal.NewFromInt(1)) {
		return invalid("faktor unit dasar harus 1")
	}
	integral := mode == "PACKAGED" || base.Dimension == "COUNT"
	for _, u := range units {
		switch {
		case u.Dimension != base.Dimension:
			return invalid("semua unit harus berdimensi sama dengan unit dasar")
		case !u.Factor.IsPositive() || !u.Step.IsPositive():
			return invalid("faktor dan step harus lebih dari nol")
		case integral && (!u.Factor.IsInteger() || !u.Step.IsInteger()):
			return invalid("faktor dan step harus bilangan bulat")
		case mode == "PACKAGED" && !u.Step.Equal(decimal.NewFromInt(1)):
			return invalid("step unit kemasan harus 1")
		}
		if product := u.Step.Mul(u.Factor.Decimal); !product.Equal(product.Truncate(6)) {
			return invalid("step x faktor melebihi 6 desimal")
		}
	}
	if mode == "POOL" || mode == "RECIPE" {
		if len(edges) > 0 {
			return httpx.Invalid("packaging_edges", "POOL tidak memakai susunan kemasan")
		}
		return nil
	}
	bad := func(reason string) error { return httpx.Invalid("packaging_edges", reason) }
	parents := make(map[uuid.UUID]bool, len(edges))
	for _, e := range edges {
		parent, ok1 := byID[e.ParentUnitID]
		child, ok2 := byID[e.ChildUnitID]
		switch {
		case !ok1 || !ok2:
			return bad("unit pada kemasan tidak ada di daftar unit")
		case e.ParentUnitID == baseUnitID:
			return bad("unit dasar tidak boleh berisi unit lain")
		case parents[e.ParentUnitID]:
			return bad("satu kemasan hanya boleh punya satu isi")
		case e.ChildCount <= 1:
			return bad("jumlah isi harus lebih dari 1")
		case !parent.Factor.Equal(child.Factor.Mul(decimal.NewFromInt(e.ChildCount))):
			return bad("faktor parent harus sama dengan jumlah isi x faktor child")
		}
		parents[e.ParentUnitID] = true
	}
	if len(parents) != len(units)-1 {
		return bad("setiap unit selain unit dasar wajib punya satu isi")
	}
	return nil
}
