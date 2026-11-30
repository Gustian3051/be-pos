package httpx

import (
	"time"

	"github.com/gin-gonic/gin"
)

// DateBounds membaca ?from dan ?to (YYYY-MM-DD, inklusif, zona toko) menjadi
// batas [start, end). Parameter kosong menghasilkan nil. Tanpa batas rentang:
// dipakai daftar berhalaman, bukan laporan.
func DateBounds(c *gin.Context, zone string) (start, end *time.Time, err error) {
	location, err := time.LoadLocation(zone)
	if err != nil {
		return nil, nil, err
	}
	day := func(field string) (*time.Time, error) {
		raw := c.Query(field)
		if raw == "" {
			return nil, nil
		}
		t, err := time.ParseInLocation(time.DateOnly, raw, location)
		if err != nil {
			return nil, Invalid(field, "format YYYY-MM-DD")
		}
		return &t, nil
	}
	first, err := day("from")
	if err != nil {
		return nil, nil, err
	}
	last, err := day("to")
	if err != nil {
		return nil, nil, err
	}
	if first != nil && last != nil && last.Before(*first) {
		return nil, nil, Invalid("to", "tidak boleh sebelum from")
	}
	if last != nil {
		next := last.AddDate(0, 0, 1)
		last = &next
	}
	return first, last, nil
}
