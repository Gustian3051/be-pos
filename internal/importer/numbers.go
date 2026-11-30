package importer

import (
	"errors"
	"regexp"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/pos/backend/internal/platform/num"
)

// Aturan teks sama dengan input di layar: kelompok ribuan tidak diawali 0.
var (
	grouped    = regexp.MustCompile(`^[1-9]\d{0,2}(\.\d{3})+(,\d+)?$`)
	plain      = regexp.MustCompile(`^\d+([.,]\d+)?$`)
	moneyText  = regexp.MustCompile(`^(\d+|\d{1,3}(\.\d{3})+)$`)
	scientific = regexp.MustCompile(`^\d+(\.\d+)?([eE]\+?\d+)?$`)
)

func isDecimal(s string) bool {
	_, err := decimal.NewFromString(s)
	return err == nil
}

// quantity membaca jumlah nonnegatif dengan paling banyak 6 desimal.
func quantity(c Cell) (num.Qty, error) {
	bad := errors.New("harus angka, paling banyak 6 desimal")
	text := c.Text
	switch {
	case c.Number:
		d, err := decimal.NewFromString(text)
		if err != nil || d.IsNegative() {
			return num.Qty{}, bad
		}
		// Excel menyimpan pecahan sebagai float; buang galat di digit ekor.
		rounded := d.Round(6)
		if d.Sub(rounded).Abs().GreaterThan(decimal.New(1, -9)) {
			return num.Qty{}, bad
		}
		text = rounded.String()
	case grouped.MatchString(text):
		text = strings.Replace(strings.ReplaceAll(text, ".", ""), ",", ".", 1)
	case plain.MatchString(text):
		text = strings.Replace(text, ",", ".", 1)
	default:
		return num.Qty{}, bad
	}
	q, err := num.ParseQty(text)
	if err != nil {
		return num.Qty{}, bad
	}
	return q, nil
}

// money membaca rupiah bulat.
func money(c Cell) (num.Money, error) {
	bad := errors.New("harus rupiah bulat, misalnya 14000 atau 14.000")
	text := c.Text
	switch {
	case c.Number:
		q, err := quantity(c)
		if err != nil || !q.IsInteger() {
			return 0, bad
		}
		text = q.Truncate(0).String()
	case moneyText.MatchString(text):
		text = strings.ReplaceAll(text, ".", "")
	default:
		return 0, bad
	}
	m, err := num.ParseMoney(text)
	if err != nil {
		return 0, bad
	}
	return m, nil
}

var errScientific = errors.New("tertulis dalam notasi ilmiah; ketik angka lengkapnya")

// digits membaca barcode atau SKU yang tersimpan sebagai angka. Excel hanya
// menyimpan 15 digit, jadi yang lebih panjang sudah rusak.
func digits(c Cell) (string, error) {
	if !c.Number {
		if scientificText.MatchString(c.Text) {
			return "", errScientific
		}
		return c.Text, nil
	}
	if !scientific.MatchString(c.Text) {
		return "", errors.New("berupa angka yang tidak utuh; ubah format sel menjadi teks")
	}
	d, err := decimal.NewFromString(c.Text)
	if err != nil || !d.IsInteger() {
		return "", errors.New("berupa angka yang tidak utuh; ubah format sel menjadi teks")
	}
	s := d.Truncate(0).String()
	if len(s) > 15 {
		return "", errors.New("lebih dari 15 digit di sel angka sudah diubah Excel; ketik ulang sebagai teks")
	}
	return s, nil
}
