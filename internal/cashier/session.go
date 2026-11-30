// Package cashier mengurus shift dan kas laci (BR-11).
package cashier

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

type Session struct {
	ID          uuid.UUID
	RegisterID  uuid.UUID
	UserID      uuid.UUID
	Status      string
	OpeningCash num.Money
	Version     int64
}

func errClosed() error { return httpx.Conflict("SHIFT_CLOSED", "Shift sudah ditutup.") }

// lockSession mengunci baris shift sampai commit.
func lockSession(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Session, error) {
	var s Session
	err := tx.QueryRow(ctx, `SELECT id,register_id,user_id,status,opening_cash_rp,version FROM cashier_sessions WHERE id=$1 FOR UPDATE`, id).
		Scan(&s.ID, &s.RegisterID, &s.UserID, &s.Status, &s.OpeningCash, &s.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, httpx.NotFound()
	}
	return s, err
}

// LockOpenSession dipakai checkout dan pembelian tunai: shift harus milik
// pengguna dan masih terbuka, dan tidak bisa ditutup sampai transaksi selesai.
func LockOpenSession(ctx context.Context, tx pgx.Tx, sessionID, userID uuid.UUID) (Session, error) {
	s, err := lockSession(ctx, tx, sessionID)
	switch {
	case err != nil:
		return s, err
	case s.UserID != userID:
		return s, httpx.NotFound()
	case s.Status != "OPEN":
		return s, errClosed()
	}
	return s, nil
}

// ExpectedCash = modal awal + kas masuk - kas keluar.
func ExpectedCash(ctx context.Context, q db.Querier, sessionID uuid.UUID) (num.Money, error) {
	var total num.Money
	err := q.QueryRow(ctx, `SELECT (s.opening_cash_rp + coalesce(sum(CASE m.direction WHEN 'IN' THEN m.amount_rp ELSE -m.amount_rp END),0))::bigint
		FROM cashier_sessions s LEFT JOIN cash_movements m ON m.cashier_session_id=s.id
		WHERE s.id=$1 GROUP BY s.id`, sessionID).Scan(&total)
	return total, err
}

type Movement struct {
	SessionID  uuid.UUID
	SourceID   uuid.UUID
	ActorID    uuid.UUID
	Direction  string // IN atau OUT
	SourceType string // lihat CHECK cash_movements.source_type
	Amount     num.Money
}

// Record menambah mutasi kas; pemanggil sudah memegang lock shift.
func Record(ctx context.Context, tx pgx.Tx, m Movement) error {
	_, err := tx.Exec(ctx, `INSERT INTO cash_movements(cashier_session_id,direction,amount_rp,source_type,source_id,actor_id)
		VALUES($1,$2,$3,$4,$5,$6)`, m.SessionID, m.Direction, m.Amount, m.SourceType, m.SourceID, m.ActorID)
	return err
}

// LockAnyOpenSession mengunci shift terbuka milik siapa pun. Hanya untuk
// pemegang izin retur, kas atau koreksi: uangnya ada di laci kasir itu.
func LockAnyOpenSession(ctx context.Context, tx pgx.Tx, sessionID uuid.UUID) (Session, error) {
	s, err := lockSession(ctx, tx, sessionID)
	if err == nil && s.Status != "OPEN" {
		err = errClosed()
	}
	return s, err
}

// RequireCash menolak uang keluar melebihi isi laci; pemanggil memegang lock shift.
func RequireCash(ctx context.Context, tx pgx.Tx, sessionID uuid.UUID, amount num.Money) error {
	expected, err := ExpectedCash(ctx, tx, sessionID)
	if err == nil && amount > expected {
		err = httpx.Conflict("INSUFFICIENT_DRAWER_CASH", "Kas laci tidak mencukupi.")
	}
	return err
}
