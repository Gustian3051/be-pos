package num

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/shopspring/decimal"
)

// Qty adalah kuantitas atau faktor dengan maksimal 6 desimal (numeric(20,6)).
type Qty struct{ decimal.Decimal }

var qtyPattern = regexp.MustCompile(`^\d{1,14}(\.\d{1,6})?$`)

// ParseQty menerima desimal biasa nonnegatif. Pemanggil menolak nol bila perlu.
func ParseQty(s string) (Qty, error) {
	if !qtyPattern.MatchString(s) {
		return Qty{}, fmt.Errorf("kuantitas tidak valid: %q", s)
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return Qty{}, err
	}
	return Qty{d}, nil
}

func QtyFromInt(v int64) Qty { return Qty{decimal.NewFromInt(v)} }

func (q Qty) MarshalJSON() ([]byte, error) { return json.Marshal(q.String()) }

func (q *Qty) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return errors.New("kuantitas harus berupa string")
	}
	v, err := ParseQty(s)
	if err != nil {
		return err
	}
	*q = v
	return nil
}

func (q *Qty) Scan(src any) error { return q.Decimal.Scan(src) }

func (q Qty) Value() (driver.Value, error) { return q.String(), nil }

var maxMoney = decimal.NewFromInt(int64(^uint64(0) >> 1))

// RoundHalfUp membulatkan ke rupiah utuh; setengah menjauhi nol.
func RoundHalfUp(d decimal.Decimal) (Money, error) {
	r := d.Round(0)
	if r.Abs().GreaterThan(maxMoney) {
		return 0, ErrOverflow
	}
	return Money(r.IntPart()), nil
}

func LineTotal(q Qty, unitPrice Money) (Money, error) {
	return RoundHalfUp(q.Mul(decimal.NewFromInt(int64(unitPrice))))
}
