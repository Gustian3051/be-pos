// Package seed mengisi data contoh untuk mencoba aplikasi: satu akun untuk
// tiap role, satu terminal, satu supplier, dan barang beserta stoknya. Hanya
// menambah yang belum ada; menolak toko yang sudah berjualan.
package seed

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/importer"
	"github.com/pos/backend/internal/platform/clock"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
)

// Account adalah akun contoh. Role tambahan selalu didampingi role dasar,
// karena sendirian ia tidak bisa membuka layar apa pun.
type Account struct {
	Username, Name string
	Roles          []string
}

var Accounts = []Account{
	{"pemilik", "Pemilik", []string{"OWNER"}},
	{"admin", "Admin Toko", []string{"ADMIN"}},
	{"kasir", "Kasir Satu", []string{"CASHIER"}},
	{"harga", "Admin Harga", []string{"ADMIN", "PRICING"}},
	{"retur", "Kasir Retur", []string{"CASHIER", "RETUR"}},
	{"kas", "Kasir Kas", []string{"CASHIER", "KAS"}},
	{"koreksi", "Admin Koreksi", []string{"ADMIN", "KOREKSI"}},
}

type Result struct {
	Users    []string // akun yang baru dibuat
	Products int
	Warnings []importer.Issue
}

// Run menulis semuanya dalam satu transaksi.
func Run(ctx context.Context, pool *pgxpool.Pool, clk clock.Clock, password string) (Result, error) {
	var out Result
	if len(password) < 10 || len(password) > 128 {
		return out, errors.New("password harus 10 sampai 128 karakter")
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return out, err
	}
	err = db.InTx(ctx, pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		out = Result{}
		// Hak role runtime, agar query hanya melihat usaha pada scope walau
		// pool tersambung sebagai pemilik skema.
		if _, err := tx.Exec(ctx, `SET LOCAL ROLE pos_app`); err != nil {
			return err
		}
		// Idempoten: cek audit log per-usaha, bukan tabel global.
		var alreadySeeded bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM audit_logs WHERE action='seed.run' AND business_id=app_business_id())`).Scan(&alreadySeeded); err != nil {
			return err
		}
		if alreadySeeded {
			return nil
		}
		// Tolak database usaha yang sudah berjualan (bukan database kosong).
		var sold bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM sales WHERE business_id=app_business_id())`).Scan(&sold); err != nil {
			return err
		}
		if sold {
			return errors.New("database ini sudah berisi penjualan; data contoh tidak ditambahkan")
		}
		for _, a := range Accounts {
			id := uuid.New()
			tag, err := tx.Exec(ctx, `INSERT INTO users(id,username,display_name,password_hash) VALUES($1,$2,$3,$4)
				ON CONFLICT DO NOTHING`, id, a.Username, a.Name, hash)
			if err != nil {
				return err
			}
			// Akun yang sudah ada dibiarkan: password dan role tidak disentuh.
			if tag.RowsAffected() == 0 {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO user_roles(user_id,role_id) SELECT $1,id FROM roles WHERE code=ANY($2)`, id, a.Roles); err != nil {
				return err
			}
			out.Users = append(out.Users, a.Username)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO registers(id,code,name) SELECT $1,'K1','Kasir Depan'
			WHERE NOT EXISTS (SELECT 1 FROM registers)`, uuid.New()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO suppliers(id,name,phone,address) SELECT $1,'Grosir Contoh','0800000000','Jalan Contoh 1'
			WHERE NOT EXISTS (SELECT 1 FROM suppliers)`, uuid.New()); err != nil {
			return err
		}

		// Barang dicatat atas nama pemilik, lewat jalur impor yang sama dengan layar.
		actor := auth.Actor{Permissions: map[string]bool{"catalog.write": true, "pricing.write": true, "inventory.opening": true}}
		if err := tx.QueryRow(ctx, `SELECT u.id,u.display_name FROM users u JOIN user_roles ur ON ur.user_id=u.id
			JOIN roles r ON r.id=ur.role_id WHERE r.code='OWNER' AND u.is_active ORDER BY u.username LIMIT 1`).
			Scan(&actor.UserID, &actor.DisplayName); err != nil {
			return err
		}
		skip := map[string]bool{}
		existing, err := tx.Query(ctx, `SELECT sku FROM products`)
		if err != nil {
			return err
		}
		var sku string
		if _, err := pgx.ForEachRow(existing, []any{&sku}, func() error {
			skip[sku] = true
			return nil
		}); err != nil {
			return err
		}
		if list := rows(skip); len(list) > 0 {
			plan, err := importer.Import(ctx, tx, httpx.Deps{Pool: pool, Clock: clk}, actor, list, "data contoh")
			if err != nil {
				if len(plan.Errors) > 0 {
					return errors.New(plan.Errors[0].Column + ": " + plan.Errors[0].Message)
				}
				return err
			}
			out.Products, out.Warnings = len(plan.Products), plan.Warnings
		}
		if err := seedCafe(ctx, tx, clk, actor, pool); err != nil {
			return err
		}
		// Hitung ulang setelah seedCafe menambahkan produk menu RECIPE.
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM products`).Scan(&out.Products); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "seed.run", EntityType: "store",
			After: map[string]any{"users": out.Users, "products": out.Products}})
	})
	return out, err
}
