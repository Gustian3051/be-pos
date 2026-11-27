package database

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const maxTxAttempts = 15

// RetrySerializable mengulang fn ketika PostgreSQL membatalkan transaksinya
// karena konflik serialisasi atau deadlock. fn harus membuka transaksi baru
// pada setiap pemanggilan.
func RetrySerializable(ctx context.Context, fn func() error) error {
	var err error
	for attempt := 1; attempt <= maxTxAttempts; attempt++ {
		err = fn()
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "40001" && pgErr.Code != "40P01" {
			return err
		}
		backoff := time.Duration(attempt)*5*time.Millisecond + rand.N(10*time.Millisecond)
		select {
		case <-ctx.Done():
			return err
		case <-time.After(backoff):
		}
	}
	return err
}

// ShiftInStore memastikan sif milik toko tersebut. deviceID kosong berarti
// perangkat tidak diperiksa. Status sif tidak diperiksa di sini.
func ShiftInStore(ctx context.Context, tx pgx.Tx, storeID, deviceID, shiftID string) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cash_shifts WHERE id::text=lower($1) AND store_id=$2 AND ($3='' OR device_id::text=$3))`, shiftID, storeID, deviceID).Scan(&ok)
	return ok, err
}

// OptionalID memperlakukan string kosong sebagai tidak diisi.
func OptionalID(id *string) *string {
	if id == nil || *id == "" {
		return nil
	}
	return id
}

// ErrVersionConflict: data sudah diubah sejak dibaca klien.
var ErrVersionConflict = errors.New("version conflict")

// VersionError membedakan versi usang dari data yang memang tidak ada.
func VersionError(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, err error, existsQuery string, args ...any) error {
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var exists bool
	if queryErr := q.QueryRow(ctx, existsQuery, args...).Scan(&exists); queryErr != nil {
		return queryErr
	}
	if exists {
		return ErrVersionConflict
	}
	return err
}
