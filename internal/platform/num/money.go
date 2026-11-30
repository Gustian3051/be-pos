// Package num memuat tipe uang dan kuantitas exact. Di JSON keduanya string.
package num

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
)

// Money adalah rupiah utuh.
type Money int64

var moneyPattern = regexp.MustCompile(`^\d{1,19}$`)

var ErrOverflow = errors.New("nilai uang di luar batas")

// maxInput (Rp10 triliun) jauh di atas kebutuhan toko, tetapi cukup kecil agar
// penjumlahan di database tidak bisa melewati batas bigint.
const maxInput = 10_000_000_000_000

// ParseMoney menerima angka bulat nonnegatif tanpa tanda atau pemisah.
func ParseMoney(s string) (Money, error) {
	if !moneyPattern.MatchString(s) {
		return 0, fmt.Errorf("uang tidak valid: %q", s)
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v > maxInput {
		return 0, ErrOverflow
	}
	return Money(v), nil
}

func AddMoney(a, b Money) (Money, error) {
	if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b) {
		return 0, ErrOverflow
	}
	return a + b, nil
}

func (m Money) String() string { return strconv.FormatInt(int64(m), 10) }

func (m Money) MarshalJSON() ([]byte, error) { return json.Marshal(m.String()) }

// UnmarshalJSON hanya menerima string; angka JSON ditolak agar presisi klien
// tidak hilang diam-diam.
func (m *Money) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return errors.New("uang harus berupa string")
	}
	v, err := ParseMoney(s)
	if err != nil {
		return err
	}
	*m = v
	return nil
}

func (m *Money) Scan(src any) error {
	v, ok := src.(int64)
	if !ok {
		return fmt.Errorf("scan uang dari %T", src)
	}
	*m = Money(v)
	return nil
}

func (m Money) Value() (driver.Value, error) { return int64(m), nil }
