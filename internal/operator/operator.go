// Package operator berisi tindakan penyedia layanan atas usaha pelanggan. Semua
// fungsinya memakai pool pemilik skema, yang melihat seluruh usaha.
package operator

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/cashier"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/purchasing"
	"github.com/pos/backend/internal/sales"
)

type business struct {
	code  string
	scope db.Scope
}

func list(ctx context.Context, pool *pgxpool.Pool, code string) ([]business, error) {
	rows, err := pool.Query(ctx, `SELECT b.code, b.id, o.id FROM businesses b
		JOIN LATERAL (SELECT id FROM outlets WHERE business_id=b.id ORDER BY id LIMIT 1) o ON true
		WHERE $1 = '' OR b.code = upper($1) ORDER BY b.code`, code)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (b business, err error) {
		err = r.Scan(&b.code, &b.scope.Business, &b.scope.Outlet)
		return b, err
	})
}

func find(ctx context.Context, pool *pgxpool.Pool, code string) (business, error) {
	code = strings.TrimSpace(code)
	found, err := list(ctx, pool, code)
	if err == nil && (code == "" || len(found) != 1) {
		err = errors.New("usaha dengan kode itu tidak ada")
	}
	if err != nil {
		return business{}, err
	}
	return found[0], nil
}

// ResetOwner memulihkan pemilik utama (akun beremail): password baru, aktif,
// berrole OWNER, semua sesinya dicabut.
func ResetOwner(ctx context.Context, pool *pgxpool.Pool, code, password string) error {
	if err := auth.ValidPassword(password); err != nil {
		return err
	}
	target, err := find(ctx, pool, code)
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	scoped := db.WithScope(ctx, target.scope)
	return db.InTx(scoped, pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var id uuid.UUID
		err := tx.QueryRow(scoped, `UPDATE users SET password_hash=$2, is_active=true, version=version+1, updated_at=now()
			WHERE business_id=$1 AND email IS NOT NULL RETURNING id`, target.scope.Business, hash).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("usaha ini tidak punya pemilik utama beremail")
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(scoped, `INSERT INTO user_roles(user_id,role_id) SELECT $1,id FROM roles WHERE code='OWNER'
			ON CONFLICT DO NOTHING`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(scoped, `UPDATE auth_sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, id); err != nil {
			return err
		}
		return audit.Append(scoped, tx, audit.Event{Action: "operator.reset_owner", EntityType: "user", EntityID: &id})
	})
}

// SetStatus menangguhkan atau mengaktifkan usaha. Penangguhan berlaku seketika
// karena sesi diperiksa terhadap status.
func SetStatus(ctx context.Context, pool *pgxpool.Pool, code, status string) error {
	if !slices.Contains([]string{"ACTIVE", "SUSPENDED"}, status) {
		return errors.New("status harus ACTIVE atau SUSPENDED")
	}
	target, err := find(ctx, pool, code)
	if err != nil {
		return err
	}
	scoped := db.WithScope(ctx, target.scope)
	return db.InTx(scoped, pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(scoped, `UPDATE businesses SET status=$2 WHERE id=$1`, target.scope.Business, status); err != nil {
			return err
		}
		return audit.Append(scoped, tx, audit.Event{Action: "operator.status", EntityType: "business",
			EntityID: &target.scope.Business, After: map[string]string{"status": status}})
	})
}

type Result struct {
	Code       string
	Mismatches []inventory.Mismatch
}

// Reconcile memeriksa tiap usaha dalam snapshot tersendiri, dengan hak role
// runtime sehingga query hanya melihat usaha itu. Hanya membaca.
func Reconcile(ctx context.Context, pool *pgxpool.Pool) ([]Result, error) {
	all, err := list(ctx, pool, "")
	if err != nil {
		return nil, err
	}
	checks := slices.Concat(purchasing.Checks, cashier.Checks, sales.Checks)
	out := make([]Result, 0, len(all))
	for _, b := range all {
		scoped := db.WithScope(ctx, b.scope)
		r := Result{Code: b.code}
		if err := db.InTx(scoped, pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) (err error) {
			if _, err = tx.Exec(scoped, `SET LOCAL ROLE pos_app`); err != nil {
				return err
			}
			r.Mismatches, err = inventory.Reconcile(scoped, tx, checks...)
			return err
		}); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}
