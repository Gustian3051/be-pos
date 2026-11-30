package num

import "github.com/shopspring/decimal"

// Portion menghitung bagian total untuk `add` dari `whole`, setelah `done`
// sebelumnya menghabiskan `already`. Dibulatkan half-up secara kumulatif,
// sehingga semua bagian sampai penuh berjumlah tepat total.
func Portion(total Money, done, add, whole decimal.Decimal, already Money) Money {
	upTo := decimal.NewFromInt(int64(total)).Mul(done.Add(add)).DivRound(whole, 0)
	return Money(upTo.IntPart()) - already
}
