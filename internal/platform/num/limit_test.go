package num

import "testing"

// Nilai input dibatasi agar penjumlahan di database tidak bisa overflow.
func TestParseMoneyCeiling(t *testing.T) {
	if m, err := ParseMoney("10000000000000"); err != nil || m != 10_000_000_000_000 {
		t.Fatalf("batas: %v %v", m, err)
	}
	for _, s := range []string{"10000000000001", "9223372036854775807"} {
		if _, err := ParseMoney(s); err == nil {
			t.Errorf("%s diterima", s)
		}
	}
}
