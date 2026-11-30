package db

import (
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/pos/backend/internal/platform/httpx"
)

// History menambah saringan ?search, ?from dan ?to pada daftar transaksi
// (alias t). search dicocokkan sebagian ke salah satu columns; columns berasal
// dari kode, bukan dari request.
func (f *Filter) History(c *gin.Context, zone string, columns ...string) error {
	search, err := httpx.OptionalText("search", c.Query("search"), 50)
	if err != nil {
		return err
	}
	start, end, err := httpx.DateBounds(c, zone)
	if err != nil {
		return err
	}
	if search != "" {
		conditions := make([]string, len(columns))
		for i, column := range columns {
			conditions[i] = column + " ILIKE ?"
		}
		f.Add("("+strings.Join(conditions, " OR ")+")", Like(search))
	}
	if start != nil {
		f.Add("t.posted_at >= ?", *start)
	}
	if end != nil {
		f.Add("t.posted_at < ?", *end)
	}
	return nil
}
