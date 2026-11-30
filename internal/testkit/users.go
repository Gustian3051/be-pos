package testkit

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"

	"github.com/pos/backend/internal/auth"
)

const Password = "rahasia-uji-123"

var userSeq atomic.Int64

// CreateUser menyisipkan pengguna aktif dengan role tertentu.
func (a *App) CreateUser(roles ...string) (id uuid.UUID, username string) {
	a.T.Helper()
	ctx := context.Background()
	username = fmt.Sprintf("%s%d", strings.ToLower(strings.Join(roles, ".")), userSeq.Add(1))
	hash, err := auth.HashPassword(Password)
	if err != nil {
		a.T.Fatal(err)
	}
	id = uuid.New()
	if _, err := a.Owner.Exec(ctx, `INSERT INTO users(id,username,display_name,password_hash) VALUES($1,$2,$3,$4)`,
		id, username, "Uji "+username, hash); err != nil {
		a.T.Fatal(err)
	}
	if _, err := a.Owner.Exec(ctx, `INSERT INTO user_roles(user_id,role_id) SELECT $1,id FROM roles WHERE code=ANY($2)`, id, roles); err != nil {
		a.T.Fatal(err)
	}
	return id, username
}

// Login mengembalikan klien dengan cookie dan CSRF dari respons login.
func (a *App) Login(username, password string) (*Client, Response) {
	c := a.Anonymous()
	r := c.Do("POST", "/api/v1/auth/login", map[string]string{"username": username, "password": password})
	if r.Status == 200 {
		c.Cookies, c.CSRF = r.Cookies, r.Str("data", "csrf_token")
	}
	return c, r
}

// As membuat pengguna baru dengan role tersebut lalu login.
func (a *App) As(roles ...string) *Client {
	a.T.Helper()
	id, username := a.CreateUser(roles...)
	c, r := a.Login(username, Password)
	if r.Status != 200 {
		a.T.Fatalf("login %v: %d %s", roles, r.Status, r.Body)
	}
	c.UserID = id
	return c
}
