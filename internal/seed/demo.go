package seed

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/clock"
	"github.com/pos/backend/internal/platform/db"
)

var demos = []struct{ name, email string }{
	{"Toko Contoh A", "pemilik@toko-a.contoh"},
	{"Toko Contoh B", "pemilik@toko-b.contoh"},
}

type DemoBusiness struct {
	Name, Email, Code string
	Result
}

// Demo membuat (sekali) dua usaha contoh lalu mengisinya. Username dan SKU
// keduanya sama, agar pemisahan antar usaha terlihat. pool: pemilik skema.
func Demo(ctx context.Context, pool *pgxpool.Pool, clk clock.Clock, password string) ([]DemoBusiness, error) {
	var out []DemoBusiness
	for _, d := range demos {
		b := DemoBusiness{Name: d.name, Email: d.email}
		var scope db.Scope
		err := pool.QueryRow(ctx, `SELECT b.code, b.id, o.id FROM users u JOIN businesses b ON b.id=u.business_id
			JOIN LATERAL (SELECT id FROM outlets WHERE business_id=b.id ORDER BY id LIMIT 1) o ON true
			WHERE lower(u.email)=$1`, d.email).Scan(&b.Code, &scope.Business, &scope.Outlet)
		if errors.Is(err, pgx.ErrNoRows) {
			var created auth.CreatedBusiness
			created, err = auth.CreateBusiness(ctx, pool, auth.NewBusiness{Name: d.name, Email: d.email,
				Username: "pemilik", DisplayName: "Pemilik", Password: password})
			b.Code, scope = created.Code, created.Scope
		}
		if err != nil {
			return nil, err
		}
		if b.Result, err = Run(db.WithScope(ctx, scope), pool, clk, password); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}
