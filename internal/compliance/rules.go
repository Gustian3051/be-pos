// Package compliance menerapkan larangan penjualan produk terbatas (BR-09).
// Daftar kode kemasan wajib ditinjau sebelum dipakai di toko.
package compliance

import (
	"net/http"
	"slices"

	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/settings"
)

var allowedCodes = map[string][]string{
	"TOBACCO":     {"PACK", "CARTON"},
	"CIGAR":       {"STICK", "PACK", "BOX"},
	"E_CIGARETTE": {"DEVICE", "CARTRIDGE", "BOTTLE", "PACK"},
}

// AllowedCodes adalah kode kemasan yang boleh dijual untuk suatu klasifikasi.
func AllowedCodes(class string) []string { return slices.Clone(allowedCodes[class]) }

// Restricted: semua klasifikasi selain GENERAL, termasuk yang tidak dikenal.
func Restricted(class string) bool { return class != "GENERAL" }

func UnitAllowed(class string, code *string) bool {
	if !Restricted(class) {
		return true
	}
	return code != nil && slices.Contains(allowedCodes[class], *code)
}

type SaleUnit struct {
	Class         string
	PackagingCode *string
}

var errRestricted = func(reason string) error {
	return httpx.NewError(http.StatusUnprocessableEntity, "RESTRICTED_SALE", "Produk terbatas tidak dapat dijual.",
		httpx.Detail{Reason: reason})
}

// CheckUnits memeriksa kebijakan toko dan satuan, dan melaporkan apakah
// kelayakan pembeli perlu dikonfirmasi.
func CheckUnits(p settings.Policy, units []SaleUnit) (requiresConfirmation bool, err error) {
	for _, u := range units {
		if !Restricted(u.Class) {
			continue
		}
		if !UnitAllowed(u.Class, u.PackagingCode) {
			return true, errRestricted("satuan terlarang")
		}
		if !p.Eligible {
			return true, errRestricted("toko belum dinyatakan layak")
		}
		requiresConfirmation = true
	}
	return requiresConfirmation, nil
}

// CheckSale menambah syarat konfirmasi kelayakan pembeli saat checkout.
func CheckSale(p settings.Policy, units []SaleUnit, confirmed *bool) error {
	required, err := CheckUnits(p, units)
	if err != nil {
		return err
	}
	if required && (confirmed == nil || !*confirmed) {
		return errRestricted("kelayakan pembeli belum dikonfirmasi")
	}
	return nil
}
