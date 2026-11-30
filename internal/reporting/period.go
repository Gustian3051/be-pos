// Package reporting berisi laporan hanya-baca dari data posted (BR-12).
package reporting

import (
	"strings"
	"time"

	"github.com/pos/backend/internal/platform/httpx"
)

const maxDays = 366

// DayRange mengubah tanggal bisnis inklusif di zona toko menjadi interval
// UTC setengah terbuka.
func DayRange(from, to string, tz *time.Location) (start, end time.Time, err error) {
	first, err := time.ParseInLocation(time.DateOnly, from, tz)
	if err != nil {
		return start, end, httpx.Invalid("from", "format YYYY-MM-DD")
	}
	last, err := time.ParseInLocation(time.DateOnly, to, tz)
	if err != nil {
		return start, end, httpx.Invalid("to", "format YYYY-MM-DD")
	}
	if last.Before(first) {
		return start, end, httpx.Invalid("to", "tidak boleh sebelum from")
	}
	next := last.AddDate(0, 0, 1)
	if next.After(first.AddDate(0, 0, maxDays)) {
		return start, end, httpx.Invalid("to", "rentang maksimal 366 hari")
	}
	return first.UTC(), next.UTC(), nil
}

// CSVSafe mencegah teks dibaca sebagai formula oleh spreadsheet. Hanya untuk
// kolom teks; angka negatif tidak dilewatkan ke sini.
func CSVSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
