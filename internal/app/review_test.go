package app_test

import (
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/importer"
	"github.com/pos/backend/internal/platform/clock"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/testkit"
)

// Lama jawaban tidak boleh membedakan akun yang ada dari yang tidak ada.
func TestLoginTimingDoesNotRevealAccounts(t *testing.T) {
	a := testkit.NewApp(t)
	_, username := a.CreateUser("CASHIER")
	fastest := func(user string) time.Duration {
		best := time.Hour
		for i := range 8 {
			// Identitas berganti agar pembatas percobaan tidak ikut mengukur.
			code := a.Code
			if i%2 == 1 {
				code = strings.ToLower(code)
			}
			start := time.Now()
			r := a.Anonymous().Do("POST", "/api/v1/auth/login", J{"code": code, "username": user, "password": strings.Repeat("x", 200)})
			if r.Status != 401 {
				t.Fatalf("%d %s", r.Status, r.Body)
			}
			best = min(best, time.Since(start))
		}
		return best
	}
	known, unknown := fastest(username), fastest("tidak-ada")
	if known*2 < unknown || unknown*2 < known {
		t.Errorf("akun ada %s, tidak ada %s", known, unknown)
	}
}

// Penguncian baris usaha (impor, perubahan OWNER) tidak boleh menahan
// penulisan lain milik usaha itu.
func TestImportDoesNotBlockTheShop(t *testing.T) {
	a := testkit.NewApp(t)
	owner := a.As("OWNER")
	tx, err := a.Pool.Begin(a.Ctx())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(a.Ctx())
	cell := func(v string) importer.Cell { return importer.Cell{Text: v} }
	rows := []importer.Row{{Line: 2, Cells: map[string]importer.Cell{
		"sku": cell("K-1"), "nama": cell("Kunci"), "kategori": cell("Umum"), "satuan": cell("pcs")}}}
	actor := auth.Actor{UserID: owner.UserID, Permissions: map[string]bool{"catalog.write": true, "pricing.write": true}}
	deps := httpx.Deps{Pool: a.Pool, Clock: clock.Real{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if plan, err := importer.Import(a.Ctx(), tx, deps, actor, rows, "uji"); err != nil {
		t.Fatalf("impor: %v %+v", err, plan.Errors)
	}
	start := time.Now()
	r := owner.Do("POST", "/api/v1/suppliers", J{"name": "Saat impor"})
	if r.Status != 201 || time.Since(start) > 3*time.Second {
		t.Fatalf("tertahan: %d %s %s", r.Status, time.Since(start), r.Body)
	}
}

// Setiap tabel usaha, satu per satu: berisi data korban, dan tidak satu baris
// pun terlihat oleh usaha lain atau tanpa scope.
func TestEveryTableIsInvisibleToOtherBusinesses(t *testing.T) {
	attacker, v := two(t)
	completeVictim(t, v)
	rows, err := attacker.App.Owner.Query(t.Context(), `SELECT table_name FROM information_schema.columns
		WHERE table_schema='public' AND column_name='business_id' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	for _, table := range tables {
		count := func(query string, args ...any) (n int) {
			t.Helper()
			var err error
			if strings.HasPrefix(query, "owner:") {
				err = attacker.App.Owner.QueryRow(t.Context(), strings.TrimPrefix(query, "owner:"), args...).Scan(&n)
			} else {
				err = attacker.App.Pool.QueryRow(attacker.App.Ctx(), query, args...).Scan(&n)
			}
			if err != nil {
				t.Fatalf("%s: %v", table, err)
			}
			return n
		}
		if count(`owner:SELECT count(*) FROM `+table+` WHERE business_id=$1`, v.app.Scope.Business) == 0 {
			t.Errorf("%s: korban tidak punya baris, jadi tidak teruji", table)
		}
		if n := count(`SELECT count(*) FROM `+table+` WHERE business_id <> $1`, attacker.App.Scope.Business); n != 0 {
			t.Errorf("%s: %d baris usaha lain terlihat", table, n)
		}
	}
}
