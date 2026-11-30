package inventory_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

func qty(s string) num.Qty {
	v, err := num.ParseQty(s)
	if err != nil {
		panic(err)
	}
	return v
}

// ID berurutan agar urutan alokasi dapat diprediksi.
var (
	sachet  = uuid.MustParse("00000000-0000-0000-0000-000000000001")
	renceng = uuid.MustParse("00000000-0000-0000-0000-000000000002")
	dus     = uuid.MustParse("00000000-0000-0000-0000-000000000003")
)

func coffee() *inventory.State {
	return &inventory.State{
		ProductID: uuid.New(), Mode: "PACKAGED", BaseQty: qty("0"),
		Units: map[uuid.UUID]inventory.UnitInfo{
			sachet:  {ID: sachet, Factor: qty("1")},
			renceng: {ID: renceng, Factor: qty("10"), ParentOf: &sachet, ChildCount: 10},
			dus:     {ID: dus, Factor: qty("100"), ParentOf: &renceng, ChildCount: 10},
		},
		Buckets: map[uuid.UUID]int64{},
	}
}

func receive(t *testing.T, s *inventory.State, unit uuid.UUID, q string, cost num.Money) {
	t.Helper()
	if _, err := s.Receive("RECEIPT", uuid.New(), unit, qty(q), cost); err != nil {
		t.Fatal(err)
	}
}

func line(unit uuid.UUID, q string, no int) inventory.IssueLine {
	return inventory.IssueLine{SourceItemID: uuid.New(), ProductUnitID: unit, Quantity: qty(q), LineNo: no}
}

func code(t *testing.T, err error) string {
	t.Helper()
	var e *httpx.Error
	if !errors.As(err, &e) {
		t.Fatalf("bukan error domain: %v", err)
	}
	return e.Code
}

func assertState(t *testing.T, s *inventory.State, base string, value num.Money, buckets map[uuid.UUID]int64) {
	t.Helper()
	if s.BaseQty.String() != base || s.Value != value {
		t.Fatalf("saldo %s / %d, mau %s / %d", s.BaseQty.String(), s.Value, base, value)
	}
	for unit, want := range buckets {
		if s.Buckets[unit] != want {
			t.Fatalf("bucket %v = %d, mau %d", unit, s.Buckets[unit], want)
		}
	}
}

func TestVectorA_MixedUnitCoffee(t *testing.T) {
	s := coffee()
	receive(t, s, dus, "5", 750000)
	assertState(t, s, "500", 750000, map[uuid.UUID]int64{dus: 5, renceng: 0, sachet: 0})

	demand := map[uuid.UUID]num.Qty{sachet: qty("3"), renceng: qty("2"), dus: qty("1")}
	plan, err := s.PlanUnpack(demand)
	if err != nil {
		t.Fatal(err)
	}
	want := []inventory.UnpackStep{{ParentProductUnitID: dus, ParentQuantity: 1, ChildProductUnitID: renceng},
		{ParentProductUnitID: renceng, ParentQuantity: 1, ChildProductUnitID: sachet}}
	if !reflect.DeepEqual(plan, want) {
		t.Fatalf("rencana %+v", plan)
	}
	if err := s.ValidatePlan(demand, plan); err != nil {
		t.Fatal(err)
	}
	for _, step := range plan {
		moves, err := s.Unpack(uuid.New(), step)
		if err != nil || len(moves) != 2 || !moves[0].BaseDelta.IsZero() || moves[0].ValueDelta != 0 || moves[1].ValueDelta != 0 {
			t.Fatalf("unpack %+v %v", moves, err)
		}
	}
	assertState(t, s, "500", 750000, map[uuid.UUID]int64{dus: 4, renceng: 9, sachet: 10})

	lines := []inventory.IssueLine{line(sachet, "3", 1), line(renceng, "2", 2), line(dus, "1", 3)}
	moves, cogs, err := s.Issue("SALE", lines)
	if err != nil || len(moves) != 3 {
		t.Fatal(err)
	}
	total := cogs[lines[0].SourceItemID] + cogs[lines[1].SourceItemID] + cogs[lines[2].SourceItemID]
	if total != 184500 || cogs[lines[0].SourceItemID] != 4500 || cogs[lines[2].SourceItemID] != 150000 {
		t.Fatalf("COGS %v", cogs)
	}
	assertState(t, s, "377", 565500, map[uuid.UUID]int64{dus: 3, renceng: 7, sachet: 7})
	if _, _, err := s.Issue("SALE", []inventory.IssueLine{line(dus, "4", 1)}); code(t, err) != "INSUFFICIENT_STOCK" {
		t.Fatalf("4 dus: %v", err)
	}
}

func TestVectorB_WeightAndRemainder(t *testing.T) {
	gram, kg := sachet, renceng
	s := &inventory.State{ProductID: uuid.New(), Mode: "POOL", BaseQty: qty("0"), Buckets: map[uuid.UUID]int64{},
		Units: map[uuid.UUID]inventory.UnitInfo{gram: {ID: gram, Factor: qty("1")}, kg: {ID: kg, Factor: qty("1000")}}}
	receive(t, s, gram, "1000", 12000)
	receive(t, s, gram, "2000", 25000)
	l := line(kg, "0.25", 1)
	moves, cogs, err := s.Issue("SALE", []inventory.IssueLine{l})
	if err != nil || cogs[l.SourceItemID] != 3083 || moves[0].BucketDelta != nil || moves[0].BaseDelta.String() != "-250" {
		t.Fatalf("%v %v %+v", err, cogs, moves)
	}
	assertState(t, s, "2750", 33917, nil)
	rest := line(gram, "2750", 1)
	if _, cogs, err = s.Issue("SALE", []inventory.IssueLine{rest}); err != nil || cogs[rest.SourceItemID] != 33917 {
		t.Fatalf("%v %v", err, cogs)
	}
	assertState(t, s, "0", 0, nil)
	if plan, err := s.PlanUnpack(nil); err != nil || len(plan) != 0 {
		t.Fatalf("POOL tidak punya rencana: %v %v", plan, err)
	}
}

func TestVectorC_PhysicalPackageConflict(t *testing.T) {
	s := coffee()
	receive(t, s, sachet, "120", 120000)
	if _, err := s.PlanUnpack(map[uuid.UUID]num.Qty{dus: qty("1")}); code(t, err) != "PACKAGE_UNAVAILABLE" {
		t.Fatalf("%v", err)
	}
	if _, _, err := s.Issue("SALE", []inventory.IssueLine{line(dus, "1", 1)}); code(t, err) != "PACKAGE_UNAVAILABLE" {
		t.Fatalf("%v", err)
	}
	assertState(t, s, "120", 120000, map[uuid.UUID]int64{sachet: 120, dus: 0})
	if plan, err := s.PlanUnpack(map[uuid.UUID]num.Qty{sachet: qty("3")}); err != nil || len(plan) != 0 {
		t.Fatalf("3 sachet: %v %v", plan, err)
	}
}

func TestAllocationSumsExactly(t *testing.T) {
	s := coffee()
	receive(t, s, sachet, "3", 100)
	lines := []inventory.IssueLine{line(sachet, "1", 1), line(sachet, "1", 2), line(sachet, "1", 3)}
	_, cogs, err := s.Issue("SALE", lines)
	if err != nil {
		t.Fatal(err)
	}
	got := []num.Money{cogs[lines[0].SourceItemID], cogs[lines[1].SourceItemID], cogs[lines[2].SourceItemID]}
	if !reflect.DeepEqual(got, []num.Money{33, 34, 33}) {
		t.Fatalf("%v", got)
	}
	assertState(t, s, "0", 0, nil)
}

func TestPlanValidation(t *testing.T) {
	s := coffee()
	receive(t, s, dus, "5", 750000)
	receive(t, s, sachet, "5", 7500)
	open := func(p uuid.UUID, n int64, c uuid.UUID) inventory.UnpackStep {
		return inventory.UnpackStep{ParentProductUnitID: p, ParentQuantity: n, ChildProductUnitID: c}
	}
	three := map[uuid.UUID]num.Qty{sachet: qty("3")}
	bad := map[string][]inventory.UnpackStep{
		"percuma":        {open(dus, 1, renceng)},
		"berlebih":       {open(dus, 1, renceng), open(renceng, 1, sachet)},
		"edge salah":     {open(dus, 1, sachet)},
		"stok tidak ada": {open(renceng, 1, sachet)},
		"jumlah nol":     {open(dus, 0, renceng)},
	}
	for name, plan := range bad {
		if err := s.ValidatePlan(three, plan); err == nil || code(t, err) != "INVALID_UNPACK_PLAN" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := s.ValidatePlan(map[uuid.UUID]num.Qty{sachet: qty("8")}, nil); err == nil {
		t.Error("rencana kosong untuk permintaan yang butuh pembukaan diterima")
	}
	plan, err := s.PlanUnpack(map[uuid.UUID]num.Qty{sachet: qty("208")})
	if err != nil {
		t.Fatal(err)
	}
	want := []inventory.UnpackStep{open(dus, 3, renceng), open(renceng, 21, sachet)}
	if !reflect.DeepEqual(plan, want) {
		t.Fatalf("rencana besar %+v", plan)
	}
	if err := s.ValidatePlan(map[uuid.UUID]num.Qty{sachet: qty("208")}, plan); err != nil {
		t.Fatal(err)
	}
	assertState(t, s, "505", 757500, map[uuid.UUID]int64{dus: 5, renceng: 0, sachet: 5})
}

func TestRejectsBadQuantities(t *testing.T) {
	s := coffee()
	if _, err := s.Receive("RECEIPT", uuid.New(), sachet, qty("1.5"), 10); err == nil {
		t.Error("kemasan pecahan diterima")
	}
	if _, err := s.Receive("RECEIPT", uuid.New(), sachet, qty("0"), 10); err == nil {
		t.Error("nol diterima")
	}
	if _, err := s.Receive("RECEIPT", uuid.New(), uuid.New(), qty("1"), 10); err == nil {
		t.Error("unit asing diterima")
	}
	if _, err := s.Receive("RECEIPT", uuid.New(), dus, qty("99999999999999"), 10); err == nil {
		t.Error("overflow kuantitas diterima")
	}
	assertState(t, s, "0", 0, nil)
}
