// Package payments memvalidasi pembayaran lunas (BR-10). Pembayaran non-tunai
// hanya dicatat manual, tidak diverifikasi ke bank.
package payments

import (
	"net/http"

	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

type Input struct {
	Method            string     `json:"method"`
	Amount            num.Money  `json:"amount_rp"`
	Tendered          *num.Money `json:"tendered_rp,omitempty"`
	ExternalReference string     `json:"external_reference,omitempty"`
	CashSource        string     `json:"cash_source,omitempty"`
}

type Payment struct {
	Input
	Change       *num.Money `json:"change_rp,omitempty"`
	Verification string     `json:"verification"`
}

const (
	maxPayments = 10
	manual      = "MANUAL"
)

func mismatch(reason string) error {
	return httpx.NewError(http.StatusUnprocessableEntity, "PAYMENT_MISMATCH", "Pembayaran tidak sesuai.",
		httpx.Detail{Field: "payments", Reason: reason})
}

// validate memeriksa aturan bersama; each memeriksa aturan per jenis dokumen.
func validate(total num.Money, in []Input, each func(Input, *Payment) error) ([]Payment, error) {
	if len(in) < 1 || len(in) > maxPayments {
		return nil, mismatch("jumlah pembayaran 1 sampai 10")
	}
	out := make([]Payment, len(in))
	var sum num.Money
	for i, p := range in {
		if p.Method != "CASH" && p.Method != "QRIS" && p.Method != "TRANSFER" {
			return nil, mismatch("metode tidak dikenal")
		}
		if p.Amount <= 0 {
			return nil, mismatch("nominal harus lebih dari 0")
		}
		var err error
		if sum, err = num.AddMoney(sum, p.Amount); err != nil {
			return nil, mismatch("nominal di luar batas")
		}
		reference, err := httpx.OptionalText("external_reference", p.ExternalReference, 100)
		if err != nil {
			return nil, err
		}
		p.ExternalReference = reference
		if p.Method != "CASH" && (reference == "" || p.Tendered != nil || p.CashSource != "") {
			return nil, mismatch("non-tunai wajib referensi, tanpa uang diterima atau sumber kas")
		}
		out[i] = Payment{Input: p, Verification: manual}
		if err := each(p, &out[i]); err != nil {
			return nil, err
		}
	}
	if sum != total {
		return nil, mismatch("jumlah pembayaran harus sama dengan total")
	}
	return out, nil
}

// ValidateSale: paling banyak satu tunai; kembalian dihitung server.
func ValidateSale(total num.Money, in []Input) ([]Payment, error) {
	cash := 0
	return validate(total, in, func(p Input, out *Payment) error {
		if p.CashSource != "" {
			return mismatch("penjualan tidak memakai sumber kas")
		}
		if p.Method != "CASH" {
			return nil
		}
		cash++
		if cash > 1 {
			return mismatch("hanya satu pembayaran tunai")
		}
		if p.Tendered == nil || *p.Tendered < p.Amount {
			return mismatch("uang diterima kurang")
		}
		change := *p.Tendered - p.Amount
		out.Change = &change
		return nil
	})
}

// ValidatePurchase: tunai harus menyebut sumbernya, satu entri per sumber.
func ValidatePurchase(total num.Money, in []Input) ([]Payment, error) {
	sources := map[string]bool{}
	return validate(total, in, func(p Input, _ *Payment) error {
		if p.Tendered != nil {
			return mismatch("pembelian tidak memakai uang diterima")
		}
		if p.Method != "CASH" {
			return nil
		}
		if p.CashSource != "REGISTER" && p.CashSource != "EXTERNAL" {
			return mismatch("cash_source REGISTER atau EXTERNAL")
		}
		if sources[p.CashSource] {
			return mismatch("satu pembayaran tunai per sumber")
		}
		sources[p.CashSource] = true
		return nil
	})
}
