package sales

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var ErrInvalidBusinessTime = errors.New("business time out of range")
var ErrSaleIDConflict = errors.New("sale id already used with different content")

const (
	maxClockSkew     = 5 * time.Minute
	maxOnlineAge     = 72 * time.Hour
	maxOfflineAge    = 31 * 24 * time.Hour
	maxPaymentAmount = 1_000_000_000_000_000
)

func validBusinessTime(at time.Time, offline bool) bool {
	age := maxOnlineAge
	if offline {
		age = maxOfflineAge
	}
	now := time.Now()
	return !at.After(now.Add(maxClockSkew)) && !at.Before(now.Add(-age))
}

// requestHash merangkum isi yang menentukan nilai penjualan. Sif, catatan, dan
// waktu sengaja tidak ikut agar boleh diperbaiki saat kirim ulang.
func requestHash(in CreateInput) string {
	type item struct {
		Unit               string
		Quantity, Discount int64
		Tier               string
	}
	type payment struct {
		Method string
		Amount int64
	}
	canonical := struct {
		Items                         []item
		Payments                      []payment
		TransactionDiscount, Rounding int64
		Customer                      string
	}{TransactionDiscount: in.TransactionDiscount, Rounding: in.Rounding}
	for _, v := range in.Items {
		canonical.Items = append(canonical.Items, item{strings.ToLower(v.ProductUnitID), v.QuantityMilli, v.Discount, v.PriceTier})
	}
	for _, v := range in.Payments {
		canonical.Payments = append(canonical.Payments, payment{v.Method, v.Amount})
	}
	if in.CustomerID != nil {
		canonical.Customer = strings.ToLower(*in.CustomerID)
	}
	raw, _ := json.Marshal(canonical)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
