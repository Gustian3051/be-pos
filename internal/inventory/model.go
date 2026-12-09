// Package inventory adalah satu-satunya jalur yang mengubah saldo stok
// (BR-04, BR-05, BR-08). Aturannya murni; persistensi ada di repo.go.
package inventory

import (
	"maps"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/pos/backend/internal/platform/num"
)

// UnitInfo: ParentOf adalah unit yang menjadi isi unit ini (nil untuk unit
// dasar dan mode POOL).
type UnitInfo struct {
	ID         uuid.UUID
	Factor     num.Qty
	ParentOf   *uuid.UUID
	ChildCount int64
}

type State struct {
	ProductID uuid.UUID
	Mode      string
	BaseQty   num.Qty
	Value     num.Money
	Version   int64
	Units     map[uuid.UUID]UnitInfo
	Buckets   map[uuid.UUID]int64 // hanya PACKAGED
}

const (
	Pool     = "POOL"
	Packaged = "PACKAGED"
	Recipe   = "RECIPE"
)

// Movement adalah satu baris ledger beserta saldo setelahnya.
type Movement struct {
	ProductID     uuid.UUID
	ProductUnitID uuid.UUID
	SourceItemID  uuid.UUID
	Kind          string
	BaseDelta     decimal.Decimal
	BucketDelta   *int64
	ValueDelta    int64
	QtyAfter      num.Qty
	ValueAfter    num.Money
}

type IssueLine struct {
	SourceItemID  uuid.UUID
	ProductUnitID uuid.UUID
	Quantity      num.Qty
	LineNo        int
}

type UnpackStep struct {
	ParentProductUnitID uuid.UUID `json:"parent_product_unit_id"`
	ParentQuantity      int64     `json:"parent_quantity,string"`
	ChildProductUnitID  uuid.UUID `json:"child_product_unit_id"`
}

func (s *State) clone() *State {
	c := *s
	c.Buckets = maps.Clone(s.Buckets)
	return &c
}
