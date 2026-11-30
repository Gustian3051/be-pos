package testkit

import (
	"context"

	"github.com/google/uuid"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
)

// Ctx adalah context dengan scope usaha ini, untuk memanggil kode atau pool
// langsung dari tes. Tanpa itu role runtime tidak melihat baris apa pun.
func (a *App) Ctx() context.Context { return db.WithScope(context.Background(), a.Scope) }

// NewBusiness menambah usaha lain (satu cabang, tanpa pengguna) pada database
// dan router yang sama. Helper pada hasilnya bekerja untuk usaha itu.
func (a *App) NewBusiness() *App {
	a.T.Helper()
	code, err := auth.NewBusinessCode()
	if err != nil {
		a.T.Fatal(err)
	}
	other := *a
	other.Scope, other.Code = db.Scope{Business: uuid.New(), Outlet: uuid.New()}, code
	ctx := other.Ctx()
	if _, err := a.Owner.Exec(ctx, `INSERT INTO businesses(id,code,name) VALUES($1,$2,$3)`, other.Scope.Business, code, "Usaha "+code); err != nil {
		a.T.Fatal(err)
	}
	if _, err := a.Owner.Exec(ctx, `INSERT INTO outlets(id,name,timezone) VALUES($1,'Toko','Asia/Jakarta')`, other.Scope.Outlet); err != nil {
		a.T.Fatal(err)
	}
	return &other
}
