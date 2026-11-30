package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
)

// codeAlphabet tanpa I, O, 0, 1 yang mudah tertukar saat disebut atau diketik.
const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

const defaultTimezone = "Asia/Jakarta"

// NewBusinessCode membuat kode toko acak 6 karakter.
func NewBusinessCode() (string, error) {
	raw := make([]byte, 6)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	for i, b := range raw {
		// 256 habis dibagi 32, jadi tiap karakter sama peluangnya.
		raw[i] = codeAlphabet[int(b)%len(codeAlphabet)]
	}
	return string(raw), nil
}

type NewBusiness struct {
	Name, Email, Username, DisplayName, Password string
}

type CreatedBusiness struct {
	Code  string
	Scope db.Scope
}

// CreateBusiness membuat usaha, cabang pertamanya dan akun pemilik utama. Hanya
// untuk operator: pool harus tersambung sebagai pemilik skema.
func CreateBusiness(ctx context.Context, pool *pgxpool.Pool, in NewBusiness) (CreatedBusiness, error) {
	var out CreatedBusiness
	name := strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 {
		return out, errors.New("nama usaha wajib 1 sampai 100 karakter")
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" || !strings.Contains(domain, ".") || strings.ContainsAny(email, " \t\r\n") || len(email) > 254 {
		return out, errors.New("email tidak valid")
	}
	username := normalizeUsername(in.Username)
	if !usernamePattern.MatchString(username) {
		return out, errors.New("username 3-50 karakter: huruf, angka, titik, strip")
	}
	displayName, err := validDisplayName(in.DisplayName)
	if err != nil {
		return out, err
	}
	if err := validPassword("password", in.Password); err != nil {
		return out, err
	}

	for attempt := 0; ; attempt++ {
		code, err := NewBusinessCode()
		if err != nil {
			return out, err
		}
		scope := db.Scope{Business: uuid.New(), Outlet: uuid.New()}
		scoped := db.WithScope(ctx, scope)
		err = db.InTx(scoped, pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
			if _, err := tx.Exec(scoped, `INSERT INTO businesses(id,code,name) VALUES($1,$2,$3)`, scope.Business, code, name); err != nil {
				return err
			}
			if _, err := tx.Exec(scoped, `INSERT INTO outlets(id,name,timezone) VALUES($1,$2,$3)`, scope.Outlet, name, defaultTimezone); err != nil {
				return err
			}
			id, err := insertUser(scoped, tx, username, displayName, in.Password)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(scoped, `UPDATE users SET email=$2 WHERE id=$1`, id, email); err != nil {
				return err
			}
			if _, err := tx.Exec(scoped, `INSERT INTO user_roles(user_id,role_id) SELECT $1,id FROM roles WHERE code='OWNER'`, id); err != nil {
				return err
			}
			return audit.Append(scoped, tx, audit.Event{Action: "business.create", EntityType: "business", EntityID: &scope.Business})
		})
		switch {
		case db.IsUnique(err, "businesses_code_key") && attempt < 5:
			continue
		case db.IsUnique(err, "users_email_key"):
			return out, httpx.Conflict("DUPLICATE_EMAIL", "Email sudah dipakai.")
		case err != nil:
			return out, err
		}
		return CreatedBusiness{Code: code, Scope: scope}, nil
	}
}
