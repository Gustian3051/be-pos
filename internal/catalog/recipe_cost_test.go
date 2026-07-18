package catalog

import (
	"math"
	"math/big"
	"testing"
)

func TestCalculateRecipeHPPForMenu(t *testing.T) {
	// Satu resep menghasilkan dua porsi: bahan A 2 x Rp3.000 dan bahan B 1 x Rp4.000.
	total := new(big.Int)
	total.Add(total, new(big.Int).Mul(big.NewInt(2_000), big.NewInt(3_000)))
	total.Add(total, new(big.Int).Mul(big.NewInt(1_000), big.NewInt(4_000)))

	hpp, err := calculateRecipeHPP(total, 2_000)
	if err != nil {
		t.Fatal(err)
	}
	if hpp != 5_000 {
		t.Fatalf("expected HPP Rp5.000 per portion, got %d", hpp)
	}
}

func TestCalculateRecipeHPPRejectsInvalidYield(t *testing.T) {
	if _, err := calculateRecipeHPP(big.NewInt(1), 0); err == nil {
		t.Fatal("expected invalid recipe error")
	}
}

func TestCalculateRecipeHPPRejectsOverflow(t *testing.T) {
	total := new(big.Int).Mul(big.NewInt(math.MaxInt64), big.NewInt(2))
	if _, err := calculateRecipeHPP(total, 1); err == nil {
		t.Fatal("expected overflow error")
	}
}
