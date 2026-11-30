// Package master memuat alur tulis yang sama untuk data induk: buat dan ubah
// dengan If-Match, dalam satu transaksi bersama audit.
package master

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
)

// Row adalah satu baris data induk.
type Row interface {
	Key() uuid.UUID
	RowVersion() int64
}

// Table menjelaskan satu data induk.
type Table[T Row] struct {
	Entity string // nama untuk audit, mis. "category"
	Query  string // "SELECT ... FROM tabel t"
	Scan   func(pgx.Row) (T, error)
	// Constraint unique ke kode dan pesan 409.
	Duplicates map[string]*httpx.Error
}

func (t Table[T]) Read(ctx context.Context, q db.Querier, id uuid.UUID, suffix string) (T, error) {
	row, err := t.Scan(q.QueryRow(ctx, t.Query+` WHERE t.id=$1`+suffix, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return row, httpx.NotFound()
	}
	return row, err
}

func (t Table[T]) translate(err error) error {
	for constraint, replacement := range t.Duplicates {
		if db.IsUnique(err, constraint) {
			return replacement
		}
	}
	return err
}

// Create menjalankan insert, membaca ulang barisnya, lalu merespons 201.
func (t Table[T]) Create(c *gin.Context, d httpx.Deps, id uuid.UUID, insert func(context.Context, pgx.Tx) error) {
	ctx := c.Request.Context()
	actor := auth.From(c)
	var out T
	err := db.InTx(ctx, d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := insert(ctx, tx); err != nil {
			return t.translate(err)
		}
		var err error
		if out, err = t.Read(ctx, tx, id, ""); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: t.Entity + ".create", EntityType: t.Entity, EntityID: &id, After: out})
	})
	respond(c, http.StatusCreated, out, err)
}

// Patch memeriksa If-Match pada baris terkunci. apply menyimpan perubahan,
// termasuk menaikkan version. lock, bila ada, dijalankan sebelum baris dikunci.
func (t Table[T]) Patch(c *gin.Context, d httpx.Deps, lock func(context.Context, pgx.Tx) error,
	apply func(context.Context, pgx.Tx, T) error) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	version, err := httpx.IfMatch(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := auth.From(c)
	var out T
	err = db.InTx(ctx, d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if lock != nil {
			if err := lock(ctx, tx); err != nil {
				return err
			}
		}
		before, err := t.Read(ctx, tx, id, " FOR UPDATE OF t")
		if err != nil {
			return err
		}
		if before.RowVersion() != version {
			return httpx.VersionMismatch()
		}
		if err := apply(ctx, tx, before); err != nil {
			return t.translate(err)
		}
		if out, err = t.Read(ctx, tx, id, ""); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: t.Entity + ".update", EntityType: t.Entity, EntityID: &id, Before: before, After: out})
	})
	respond(c, http.StatusOK, out, err)
}

func respond[T Row](c *gin.Context, status int, out T, err error) {
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.SetETag(c, out.RowVersion())
	httpx.Data(c, status, out)
}
