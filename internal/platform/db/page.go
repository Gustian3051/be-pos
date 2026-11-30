package db

import (
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/platform/httpx"
)

// Filter mengumpulkan kondisi WHERE beserta argumennya.
type Filter struct {
	where []string
	Args  []any
}

// Add menambah kondisi; setiap "?" diganti nomor argumen yang sama.
func (f *Filter) Add(condition string, arg any) {
	f.Args = append(f.Args, arg)
	f.where = append(f.where, strings.ReplaceAll(condition, "?", fmt.Sprintf("$%d", len(f.Args))))
}

// Raw menambah kondisi tanpa argumen.
func (f *Filter) Raw(condition string) { f.where = append(f.where, condition) }

func (f *Filter) Where() string {
	if len(f.where) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(f.where, " AND ")
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// Like membuat pola "mengandung" dengan wildcard pengguna diperlakukan literal.
func Like(s string) string { return "%" + likeEscaper.Replace(s) + "%" }

// ListNewest menulis daftar transaksi berurutan (posted_at, id) menurun.
// query berupa "SELECT ... FROM tabel t".
func ListNewest[T any](c *gin.Context, q Querier, query string, f *Filter,
	scan func(pgx.Row) (T, error), key func(T) (time.Time, uuid.UUID)) {
	parts, limit, err := httpx.Page(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if parts != nil {
		var at time.Time
		var id uuid.UUID
		if len(parts) == 2 {
			at, err = time.Parse(time.RFC3339Nano, parts[0])
			if err == nil {
				id, err = uuid.Parse(parts[1])
			}
		}
		if len(parts) != 2 || err != nil {
			httpx.Fail(c, httpx.BadCursor())
			return
		}
		n := len(f.Args)
		f.where = append(f.where, fmt.Sprintf("(t.posted_at, t.id) < ($%d, $%d)", n+1, n+2))
		f.Args = append(f.Args, at, id)
	}
	args := append(f.Args, limit+1)
	rows, err := q.Query(c.Request.Context(),
		fmt.Sprintf("%s%s ORDER BY t.posted_at DESC, t.id DESC LIMIT $%d", query, f.Where(), len(args)), args...)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (T, error) { return scan(r) })
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var next *string
	if len(items) > limit {
		items = items[:limit]
		at, id := key(items[limit-1])
		cursor := httpx.EncodeCursor(c, at.Format(time.RFC3339Nano), id.String())
		next = &cursor
	}
	httpx.List(c, items, next, limit)
}

// ListByName menulis daftar master berurutan (nama, id) dengan cursor stabil.
// query berupa "SELECT ... FROM tabel t"; key mengembalikan nama dan id baris.
func ListByName[T any](c *gin.Context, q Querier, query string, f *Filter,
	scan func(pgx.Row) (T, error), key func(T) (string, uuid.UUID)) {
	parts, limit, err := httpx.Page(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if parts != nil {
		if len(parts) != 2 {
			httpx.Fail(c, httpx.BadCursor())
			return
		}
		id, err := uuid.Parse(parts[1])
		if err != nil {
			httpx.Fail(c, httpx.BadCursor())
			return
		}
		n := len(f.Args)
		f.where = append(f.where, fmt.Sprintf("(lower(t.name), t.id) > (lower($%d), $%d)", n+1, n+2))
		f.Args = append(f.Args, parts[0], id)
	}
	args := append(f.Args, limit+1)
	rows, err := q.Query(c.Request.Context(),
		fmt.Sprintf("%s%s ORDER BY lower(t.name), t.id LIMIT $%d", query, f.Where(), len(args)), args...)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (T, error) { return scan(r) })
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var next *string
	if len(items) > limit {
		items = items[:limit]
		name, id := key(items[limit-1])
		cursor := httpx.EncodeCursor(c, name, id.String())
		next = &cursor
	}
	httpx.List(c, items, next, limit)
}
