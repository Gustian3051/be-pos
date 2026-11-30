package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
)

const (
	cookieName = "pos_session"
	actorKey   = "actor"
)

// Actor adalah pengguna pada request saat ini. Izin dibaca dari database tiap
// request, jadi pencabutan berlaku seketika.
type Actor struct {
	UserID      uuid.UUID
	SessionID   uuid.UUID
	Username    string
	DisplayName string
	Permissions map[string]bool
	Timezone    string
	Business    BusinessInfo
	Outlet      OutletInfo
	csrf        string
}

type BusinessInfo struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type OutletInfo struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

func (a Actor) Has(permission string) bool { return a.Permissions[permission] }

func (a Actor) permissionList() []string {
	list := make([]string, 0, len(a.Permissions))
	for p := range a.Permissions {
		list = append(list, p)
	}
	slices.Sort(list)
	return list
}

// From hanya boleh dipanggil di belakang Authenticate.
func From(c *gin.Context) Actor { return c.MustGet(actorKey).(Actor) }

func tokenHash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func csrfToken(token string) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte("csrf"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func newToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

var (
	errUnauthenticated = httpx.NewError(http.StatusUnauthorized, "UNAUTHENTICATED", "Silakan masuk kembali.")
	errCSRF            = httpx.NewError(http.StatusForbidden, "CSRF_INVALID", "Permintaan ditolak (CSRF).")
)

// originAllowed menerima request tanpa Origin (bukan browser), dari frontend
// yang dikonfigurasi, atau dari origin API itu sendiri (Swagger UI).
func originAllowed(r *http.Request, appOrigin string) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || origin == appOrigin {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}

// loadActor berjalan dalam scope usaha pemilik sesi (ctx).
func loadActor(ctx context.Context, q db.Querier, token string, now time.Time, idle time.Duration) (Actor, error) {
	var a Actor
	var lastSeen time.Time
	var permissions []string
	err := q.QueryRow(ctx, `
		SELECT s.id, s.last_seen_at, u.id, u.username, u.display_name, o.timezone, b.code, b.name, o.id, o.name,
		       ARRAY(SELECT DISTINCT p.code FROM user_roles ur
		             JOIN role_permissions rp ON rp.role_id = ur.role_id
		             JOIN permissions p ON p.id = rp.permission_id
		             WHERE ur.user_id = u.id)
		FROM auth_sessions s JOIN users u ON u.id = s.user_id
		JOIN businesses b ON b.id = u.business_id
		JOIN outlets o ON o.id = app_outlet_id()
		WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND u.is_active AND b.status = 'ACTIVE'
		  AND s.expires_at > $2 AND s.last_seen_at > $3`,
		tokenHash(token), now, now.Add(-idle)).
		Scan(&a.SessionID, &lastSeen, &a.UserID, &a.Username, &a.DisplayName, &a.Timezone,
			&a.Business.Code, &a.Business.Name, &a.Outlet.ID, &a.Outlet.Name, &permissions)
	if errors.Is(err, pgx.ErrNoRows) {
		return Actor{}, errUnauthenticated
	}
	if err != nil {
		return Actor{}, err
	}
	// Cukup dicatat sekali per menit agar tidak menulis di tiap request.
	if now.Sub(lastSeen) >= time.Minute {
		if _, err := q.Exec(ctx, `UPDATE auth_sessions SET last_seen_at=$2 WHERE id=$1`, a.SessionID, now); err != nil {
			return Actor{}, err
		}
	}
	a.Permissions = make(map[string]bool, len(permissions))
	for _, p := range permissions {
		a.Permissions[p] = true
	}
	a.csrf = csrfToken(token)
	return a, nil
}

// sessionScope mencari usaha pemilik token. Satu-satunya pembacaan sesi sebelum
// scope diketahui; selebihnya tunduk pada Row Level Security.
func sessionScope(ctx context.Context, q db.Querier, token string) (db.Scope, error) {
	var s db.Scope
	err := q.QueryRow(ctx, `SELECT business_id, outlet_id FROM auth_lookup_session($1)`, tokenHash(token)).Scan(&s.Business, &s.Outlet)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, errUnauthenticated
	}
	return s, err
}

// Authenticate memeriksa sesi, serta CSRF untuk method yang mengubah data, lalu
// melekatkan scope usaha pada context request.
func Authenticate(d httpx.Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, err := c.Cookie(cookieName)
		if err != nil || token == "" {
			httpx.Fail(c, errUnauthenticated)
			return
		}
		scope, err := sessionScope(c.Request.Context(), d.Pool, token)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		c.Request = c.Request.WithContext(db.WithScope(c.Request.Context(), scope))
		actor, err := loadActor(c.Request.Context(), d.Pool, token, d.Clock.Now(), d.Cfg.SessionIdleTTL)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if !originAllowed(c.Request, d.Cfg.AppOrigin) ||
				!hmac.Equal([]byte(c.GetHeader("X-CSRF-Token")), []byte(actor.csrf)) {
				httpx.Fail(c, errCSRF)
				return
			}
		}
		c.Set(actorKey, actor)
		c.Set(httpx.ActorKey, actor.UserID.String())
		c.Next()
	}
}

// Require meloloskan pengguna yang punya salah satu izin.
func Require(anyOf ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor := From(c)
		if slices.ContainsFunc(anyOf, actor.Has) {
			c.Next()
			return
		}
		httpx.Fail(c, httpx.Forbidden())
	}
}
