package auth

import (
	"errors"
	"net/http"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
)

type handler struct {
	d       httpx.Deps
	limiter *limiter
	// addresses menahan tebakan massal yang berganti identitas.
	addresses *limiter
	// dummyHash menyamakan waktu respons untuk username yang tidak ada.
	dummyHash string
}

// Register memasang route auth dan pengguna di bawah rg (/api/v1).
func Register(rg *gin.RouterGroup, d httpx.Deps) {
	dummy, err := HashPassword("tidak-pernah-dipakai")
	if err != nil {
		panic(err)
	}
	h := &handler{d: d, limiter: newLimiter(d.Cfg.LoginRateLimit, d.Cfg.LoginRateWindow),
		addresses: newLimiter(d.Cfg.LoginAddressLimit, d.Cfg.LoginRateWindow), dummyHash: dummy}
	rg.POST("/auth/login", h.login)
	g := rg.Group("", Authenticate(d))
	g.GET("/auth/me", h.me)
	g.POST("/auth/logout", h.logout)
	g.POST("/auth/change-password", h.changePassword)
	admin := g.Group("", Require("users.write"))
	admin.GET("/users", h.listUsers)
	admin.POST("/users", h.createUser)
	admin.PATCH("/users/:id", h.updateUser)
	admin.POST("/users/:id/reset-password", h.resetPassword)
	admin.GET("/roles", h.listRoles)
}

// LoginRequest: karyawan mengisi code dan username; pemilik utama boleh email.
type LoginRequest struct {
	Code     string `json:"code,omitempty"`
	Username string `json:"username,omitempty"`
	Email    string `json:"email,omitempty"`
	Password string `json:"password"`
}

type SessionUser struct {
	ID          uuid.UUID `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
}

type SessionResponse struct {
	User        SessionUser  `json:"user"`
	Permissions []string     `json:"permissions"`
	CSRFToken   string       `json:"csrf_token"`
	Timezone    string       `json:"timezone"`
	Business    BusinessInfo `json:"business"`
	Outlet      OutletInfo   `json:"outlet"`
}

func session(a Actor) SessionResponse {
	return SessionResponse{SessionUser{a.UserID, a.Username, a.DisplayName}, a.permissionList(), a.csrf, a.Timezone, a.Business, a.Outlet}
}

func (h *handler) cookie(c *gin.Context, value string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: cookieName, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: h.d.Cfg.Production(), SameSite: http.SameSiteLaxMode,
	})
}

var (
	errCredentials = httpx.NewError(http.StatusUnauthorized, "INVALID_CREDENTIALS", "Kode toko, username atau password salah.")
	errRateLimited = httpx.NewError(http.StatusTooManyRequests, "RATE_LIMITED", "Terlalu banyak percobaan. Coba lagi nanti.")
)

// @Summary  Masuk dan buat sesi
// @Tags     auth
// @Accept   json
// @Produce  json
// @Param    body body     LoginRequest true "Kredensial"
// @Success  200  {object} object{data=SessionResponse}
// @Failure  401  {object} httpx.ErrorEnvelope
// @Failure  429  {object} httpx.ErrorEnvelope
// @Router   /api/v1/auth/login [post]
func (h *handler) login(c *gin.Context) {
	if !originAllowed(c.Request, h.d.Cfg.AppOrigin) {
		httpx.Fail(c, errCSRF)
		return
	}
	var in LoginRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	// Ditolak sebelum mencari akun: kalau sesudahnya, lama jawaban membedakan akun
	// yang ada (tanpa hashing) dari yang tidak ada.
	if len(in.Password) > maxPasswordLen {
		httpx.Fail(c, errCredentials)
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	code, username := strings.ToUpper(strings.TrimSpace(in.Code)), normalizeUsername(in.Username)
	identity := "email|" + email
	if email == "" {
		identity = code + "|" + username
	}
	now := h.d.Clock.Now()
	if !h.addresses.allow(c.ClientIP(), now) || !h.limiter.allow(c.ClientIP()+"|"+identity, now) {
		httpx.Fail(c, errRateLimited)
		return
	}
	var scope db.Scope
	var userID uuid.UUID
	var hash string
	var usable bool
	query, args := `SELECT business_id,outlet_id,user_id,password_hash,usable FROM auth_lookup_login($1,$2)`, []any{code, username}
	if email != "" {
		query, args = `SELECT business_id,outlet_id,user_id,password_hash,usable FROM auth_lookup_email($1)`, []any{email}
	}
	// Teks dengan karakter kontrol tidak mungkin cocok dan ditolak database.
	err := pgx.ErrNoRows
	if !strings.ContainsFunc(code+username+email, unicode.IsControl) {
		err = h.d.Pool.QueryRow(ctx, query, args...).Scan(&scope.Business, &scope.Outlet, &userID, &hash, &usable)
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		VerifyPassword(h.dummyHash, in.Password)
		httpx.Fail(c, errCredentials)
		return
	case err != nil:
		httpx.Fail(c, err)
		return
	}
	// Usaha ditangguhkan dan akun nonaktif dijawab sama dengan password salah.
	if !VerifyPassword(hash, in.Password) || !usable {
		httpx.Fail(c, errCredentials)
		return
	}
	ctx = db.WithScope(ctx, scope)
	c.Request = c.Request.WithContext(ctx)
	token, err := newToken()
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	previous, _ := c.Cookie(cookieName)
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		// Rotasi: sesi lama pada browser ini tidak berlaku lagi.
		if previous != "" {
			// Lewat fungsi sempit: sesi lama bisa milik usaha lain.
			if _, err := tx.Exec(ctx, `SELECT auth_revoke_token($1,$2)`, tokenHash(previous), now); err != nil {
				return err
			}
		}
		id := uuid.New()
		if _, err := tx.Exec(ctx, `INSERT INTO auth_sessions(id,user_id,token_hash,created_at,last_seen_at,expires_at)
			VALUES($1,$2,$3,$4,$4,$5)`, id, userID, tokenHash(token), now, now.Add(h.d.Cfg.SessionAbsoluteTTL)); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &userID, Action: "auth.login", EntityType: "session", EntityID: &id})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	actor, err := loadActor(ctx, h.d.Pool, token, now, h.d.Cfg.SessionIdleTTL)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	h.cookie(c, token, int(h.d.Cfg.SessionAbsoluteTTL.Seconds()))
	c.Set(httpx.ActorKey, userID.String())
	httpx.Data(c, http.StatusOK, session(actor))
}

// @Summary  Pengguna, izin dan token CSRF sesi ini
// @Tags     auth
// @Produce  json
// @Success  200 {object} object{data=SessionResponse}
// @Failure  401 {object} httpx.ErrorEnvelope
// @Router   /api/v1/auth/me [get]
func (h *handler) me(c *gin.Context) { httpx.Data(c, http.StatusOK, session(From(c))) }

// @Summary  Cabut sesi
// @Tags     auth
// @Success  204
// @Security CSRFToken
// @Router   /api/v1/auth/logout [post]
func (h *handler) logout(c *gin.Context) {
	ctx := c.Request.Context()
	actor := From(c)
	err := db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE auth_sessions SET revoked_at=$2 WHERE id=$1`, actor.SessionID, h.d.Clock.Now()); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "auth.logout", EntityType: "session", EntityID: &actor.SessionID})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	h.cookie(c, "", -1)
	c.Status(http.StatusNoContent)
}

type ChangePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// 422, bukan 401: salah ketik tidak boleh mengeluarkan pengguna.
func errCurrentPassword() error { return httpx.Invalid("current_password", "password lama salah") }

// @Summary     Ganti password sendiri
// @Description Sesi lain milik pengguna ini dicabut; sesi yang dipakai tetap berlaku.
// @Tags        auth
// @Accept      json
// @Param       body body ChangePasswordRequest true "Password lama dan baru"
// @Success     204
// @Failure     422 {object} httpx.ErrorEnvelope
// @Failure     429 {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/auth/change-password [post]
func (h *handler) changePassword(c *gin.Context) {
	var in ChangePasswordRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := From(c)
	now := h.d.Clock.Now()
	// Tanpa batas, sesi yang dibajak bisa menebak password lama sepuasnya.
	if !h.limiter.allow("change|"+actor.UserID.String(), now) {
		httpx.Fail(c, errRateLimited)
		return
	}
	if err := validPassword("new_password", in.NewPassword); err != nil {
		httpx.Fail(c, err)
		return
	}
	if in.NewPassword == in.CurrentPassword {
		httpx.Fail(c, httpx.Invalid("new_password", "harus berbeda dari password lama"))
		return
	}
	var oldHash string
	if err := h.d.Pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id=$1`, actor.UserID).Scan(&oldHash); err != nil {
		httpx.Fail(c, err)
		return
	}
	if len(in.CurrentPassword) > maxPasswordLen || !VerifyPassword(oldHash, in.CurrentPassword) {
		httpx.Fail(c, errCurrentPassword())
		return
	}
	hash, err := HashPassword(in.NewPassword)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		// Syarat hash lama: reset oleh OWNER yang berbarengan tidak boleh tertimpa.
		tag, err := tx.Exec(ctx, `UPDATE users SET password_hash=$2,version=version+1,updated_at=now() WHERE id=$1 AND password_hash=$3`,
			actor.UserID, hash, oldHash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errCurrentPassword()
		}
		if _, err := tx.Exec(ctx, `UPDATE auth_sessions SET revoked_at=$3 WHERE user_id=$1 AND id<>$2 AND revoked_at IS NULL`,
			actor.UserID, actor.SessionID, now); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "user.change_password", EntityType: "user", EntityID: &actor.UserID})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
