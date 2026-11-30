package db

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Scope menyatakan usaha dan cabang yang datanya boleh disentuh. Database
// (Row Level Security) yang menegakkannya; tanpa Scope tidak ada baris.
type Scope struct{ Business, Outlet uuid.UUID }

type scopeKey struct{}

func WithScope(ctx context.Context, s Scope) context.Context {
	return context.WithValue(ctx, scopeKey{}, s)
}

func ScopeFrom(ctx context.Context) (Scope, bool) {
	s, ok := ctx.Value(scopeKey{}).(Scope)
	return s, ok
}

// applyScope dijalankan pada setiap koneksi yang dipinjam, juga tanpa Scope:
// nilai bekas peminjam sebelumnya harus selalu tertimpa. Karena melekat pada
// sesi, tidak boleh ada pooler eksternal bermode transaksi di depan database.
func applyScope(ctx context.Context, conn *pgx.Conn) (bool, error) {
	var business, outlet string
	if s, ok := ScopeFrom(ctx); ok {
		business, outlet = s.Business.String(), s.Outlet.String()
	}
	if _, err := conn.Exec(ctx, `SELECT set_config('app.business_id', $1, false), set_config('app.outlet_id', $2, false)`,
		business, outlet); err != nil {
		return false, err // koneksi dibuang
	}
	return true, nil
}

var errPrivileged = errors.New("server harus tersambung sebagai role runtime (mis. pos_app): role ini pemilik tabel, superuser, atau melewati Row Level Security, sehingga data antar usaha tidak terpisah")

// RequireRuntimeRole menolak role yang tidak tunduk pada Row Level Security.
func RequireRuntimeRole(ctx context.Context, pool *pgxpool.Pool) error {
	var privileged bool
	err := pool.QueryRow(ctx, `SELECT r.rolsuper OR r.rolbypassrls OR EXISTS(
			SELECT 1 FROM pg_tables t WHERE t.schemaname = 'public' AND pg_has_role(current_user, t.tableowner, 'USAGE'))
		FROM pg_roles r WHERE r.rolname = current_user`).Scan(&privileged)
	if err == nil && privileged {
		err = errPrivileged
	}
	return err
}
