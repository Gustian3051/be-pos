package catalog_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/pos/backend/internal/catalog"
	"github.com/pos/backend/internal/platform/num"
)

func q(s string) num.Qty {
	v, err := num.ParseQty(s)
	if err != nil {
		panic(err)
	}
	return v
}

var idA, idB, idC = uuid.New(), uuid.New(), uuid.New()

func unit(id uuid.UUID, factor, step, dim string) catalog.UnitSpec {
	return catalog.UnitSpec{UnitID: id, Factor: q(factor), Step: q(step), Dimension: dim}
}

func edge(p, c uuid.UUID, n int64) catalog.EdgeSpec {
	return catalog.EdgeSpec{ParentUnitID: p, ChildUnitID: c, ChildCount: n}
}

func TestValidateGraph(t *testing.T) {
	coffee := []catalog.UnitSpec{unit(idA, "1", "1", "COUNT"), unit(idB, "10", "1", "COUNT"), unit(idC, "100", "1", "COUNT")}
	coffeeEdges := []catalog.EdgeSpec{edge(idC, idB, 10), edge(idB, idA, 10)}
	noodle := []catalog.UnitSpec{unit(idA, "1", "1", "COUNT"), unit(idB, "40", "1", "COUNT")}
	rice := []catalog.UnitSpec{unit(idA, "1", "1", "MASS"), unit(idB, "1000", "0.25", "MASS"), unit(idC, "25000", "1", "MASS")}
	valid := []struct {
		name, mode string
		units      []catalog.UnitSpec
		edges      []catalog.EdgeSpec
	}{
		{"kopi", "PACKAGED", coffee, coffeeEdges},
		{"mi", "PACKAGED", noodle, []catalog.EdgeSpec{edge(idB, idA, 40)}},
		{"beras", "POOL", rice, nil},
	}
	for _, tc := range valid {
		if err := catalog.ValidateGraph(tc.mode, idA, tc.units, tc.edges); err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	invalid := []struct {
		name, mode string
		units      []catalog.UnitSpec
		edges      []catalog.EdgeSpec
	}{
		{"faktor base bukan 1", "POOL", []catalog.UnitSpec{unit(idA, "2", "1", "MASS")}, nil},
		{"tanpa base", "POOL", []catalog.UnitSpec{unit(idB, "1", "1", "MASS")}, nil},
		{"unit ganda", "POOL", []catalog.UnitSpec{unit(idA, "1", "1", "MASS"), unit(idA, "5", "1", "MASS")}, nil},
		{"dimensi beda", "POOL", []catalog.UnitSpec{unit(idA, "1", "1", "MASS"), unit(idB, "10", "1", "VOLUME")}, nil},
		{"siklus", "PACKAGED", coffee, []catalog.EdgeSpec{edge(idC, idB, 10), edge(idB, idC, 10)}},
		{"faktor tidak cocok", "PACKAGED", coffee, []catalog.EdgeSpec{edge(idC, idB, 9), edge(idB, idA, 10)}},
		{"child_count 1", "PACKAGED", []catalog.UnitSpec{unit(idA, "1", "1", "COUNT"), unit(idB, "1", "1", "COUNT")}, []catalog.EdgeSpec{edge(idB, idA, 1)}},
		{"non-base tanpa edge", "PACKAGED", coffee, []catalog.EdgeSpec{edge(idB, idA, 10)}},
		{"base punya child", "PACKAGED", noodle, []catalog.EdgeSpec{edge(idB, idA, 40), edge(idA, idB, 2)}},
		{"dua edge satu parent", "PACKAGED", coffee, append([]catalog.EdgeSpec{edge(idC, idA, 100)}, coffeeEdges...)},
		{"POOL ber-edge", "POOL", noodle, []catalog.EdgeSpec{edge(idB, idA, 40)}},
		{"PACKAGED faktor pecahan", "PACKAGED", []catalog.UnitSpec{unit(idA, "1", "1", "COUNT"), unit(idB, "2.5", "1", "COUNT")}, []catalog.EdgeSpec{edge(idB, idA, 2)}},
		{"PACKAGED step pecahan", "PACKAGED", []catalog.UnitSpec{unit(idA, "1", "0.5", "COUNT")}, nil},
		{"COUNT pecahan", "POOL", []catalog.UnitSpec{unit(idA, "1", "0.5", "COUNT")}, nil},
		{"step*faktor > 6 desimal", "POOL", []catalog.UnitSpec{unit(idA, "1", "1", "MASS"), unit(idB, "0.001", "0.0001", "MASS")}, nil},
		{"step nol", "POOL", []catalog.UnitSpec{unit(idA, "1", "0", "MASS")}, nil},
		{"mode asing", "FIFO", noodle, nil},
	}
	for _, tc := range invalid {
		if err := catalog.ValidateGraph(tc.mode, idA, tc.units, tc.edges); err == nil {
			t.Errorf("%s diterima", tc.name)
		}
	}
}
