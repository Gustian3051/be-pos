package auth

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
)

const (
	minPasswordLen = 10
	maxPasswordLen = 128
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9._-]{3,50}$`)

func normalizeUsername(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func validPassword(field, password string) error {
	if len(password) < minPasswordLen || len(password) > maxPasswordLen {
		return httpx.Invalid(field, "panjang password 10 sampai 128 karakter")
	}
	return nil
}

func validDisplayName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 {
		return "", httpx.Invalid("display_name", "wajib 1 sampai 100 karakter")
	}
	return name, nil
}

type RoleRef struct {
	ID   uuid.UUID `json:"id"`
	Code string    `json:"code"`
}

type User struct {
	ID          uuid.UUID `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	IsActive    bool      `json:"is_active"`
	Version     int64     `json:"version,string"`
	CreatedAt   time.Time `json:"created_at"`
	Roles       []RoleRef `json:"roles"`
}

const userColumns = `u.id,u.username,u.display_name,u.is_active,u.version,u.created_at,
	coalesce((SELECT jsonb_agg(jsonb_build_object('id',r.id,'code',r.code) ORDER BY r.code)
	          FROM user_roles ur JOIN roles r ON r.id=ur.role_id WHERE ur.user_id=u.id), '[]'::jsonb)`

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.IsActive, &u.Version, &u.CreatedAt, &u.Roles)
	return u, err
}

func getUser(ctx context.Context, q db.Querier, id uuid.UUID) (User, error) {
	u, err := scanUser(q.QueryRow(ctx, `SELECT `+userColumns+` FROM users u WHERE u.id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, httpx.NotFound()
	}
	return u, err
}

func setRoles(ctx context.Context, tx pgx.Tx, userID uuid.UUID, roleIDs []uuid.UUID) error {
	ids := slices.Clone(roleIDs)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	ids = slices.Compact(ids)
	if _, err := tx.Exec(ctx, `DELETE FROM user_roles WHERE user_id=$1`, userID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO user_roles(user_id,role_id) SELECT $1,id FROM roles WHERE id=ANY($2)`, userID, ids)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != int64(len(ids)) {
		return httpx.Invalid("role_ids", "role tidak dikenal")
	}
	return nil
}

func insertUser(ctx context.Context, tx pgx.Tx, username, displayName, password string) (uuid.UUID, error) {
	hash, err := HashPassword(password)
	if err != nil {
		return uuid.Nil, err
	}
	id := uuid.New()
	_, err = tx.Exec(ctx, `INSERT INTO users(id,username,display_name,password_hash) VALUES($1,$2,$3,$4)`,
		id, username, displayName, hash)
	if db.IsUnique(err, "users_username_key") {
		return uuid.Nil, httpx.Conflict("DUPLICATE_USERNAME", "Username sudah dipakai.")
	}
	return id, err
}

// lockOwners menserialisasi perubahan keanggotaan OWNER.
func lockOwners(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('pos.owners'))`)
	return err
}

func activeOwners(ctx context.Context, tx pgx.Tx) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM users u JOIN user_roles ur ON ur.user_id=u.id
		JOIN roles r ON r.id=ur.role_id WHERE r.code='OWNER' AND u.is_active`).Scan(&n)
	return n, err
}

// BootstrapOwner membuat OWNER pertama. Ditolak bila sudah ada owner aktif.
func BootstrapOwner(ctx context.Context, pool *pgxpool.Pool, username, displayName, password string) error {
	username = normalizeUsername(username)
	if !usernamePattern.MatchString(username) {
		return httpx.Invalid("username", "3-50 karakter: huruf, angka, titik, strip")
	}
	displayName, err := validDisplayName(displayName)
	if err != nil {
		return err
	}
	if err := validPassword("password", password); err != nil {
		return err
	}
	return db.InTx(ctx, pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := lockOwners(ctx, tx); err != nil {
			return err
		}
		n, err := activeOwners(ctx, tx)
		if err != nil {
			return err
		}
		if n > 0 {
			return httpx.Conflict("OWNER_EXISTS", "Owner aktif sudah ada.")
		}
		id, err := insertUser(ctx, tx, username, displayName, password)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO user_roles(user_id,role_id) SELECT $1,id FROM roles WHERE code='OWNER'`, id); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{Action: "user.bootstrap_owner", EntityType: "user", EntityID: &id})
	})
}

// @Summary  Daftar pengguna
// @Tags     users
// @Produce  json
// @Param    cursor query    string false "Cursor"
// @Param    limit  query    int    false "1-100"
// @Success  200    {object} object{data=[]User,meta=httpx.Meta}
// @Failure  403    {object} httpx.ErrorEnvelope
// @Router   /api/v1/users [get]
func (h *handler) listUsers(c *gin.Context) {
	parts, limit, err := httpx.Page(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	after := ""
	if parts != nil {
		after = parts[0]
	}
	rows, err := h.d.Pool.Query(c.Request.Context(),
		`SELECT `+userColumns+` FROM users u WHERE u.username > $1 ORDER BY u.username LIMIT $2`, after, limit+1)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	users, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (User, error) { return scanUser(r) })
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var next *string
	if len(users) > limit {
		users = users[:limit]
		cursor := httpx.EncodeCursor(c, users[limit-1].Username)
		next = &cursor
	}
	httpx.List(c, users, next, limit)
}

type CreateUserRequest struct {
	Username    string      `json:"username"`
	DisplayName string      `json:"display_name"`
	Password    string      `json:"password"`
	RoleIDs     []uuid.UUID `json:"role_ids"`
}

// @Summary  Buat pengguna
// @Tags     users
// @Accept   json
// @Produce  json
// @Param    body body     CreateUserRequest true "Pengguna"
// @Success  201  {object} object{data=User}
// @Failure  409  {object} httpx.ErrorEnvelope
// @Failure  422  {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/users [post]
func (h *handler) createUser(c *gin.Context) {
	var in CreateUserRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	in.Username = normalizeUsername(in.Username)
	if !usernamePattern.MatchString(in.Username) {
		httpx.Fail(c, httpx.Invalid("username", "3-50 karakter: huruf, angka, titik, strip"))
		return
	}
	name, err := validDisplayName(in.DisplayName)
	if err == nil {
		err = validPassword("password", in.Password)
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := From(c)
	var out User
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		id, err := insertUser(ctx, tx, in.Username, name, in.Password)
		if err != nil {
			return err
		}
		if err := setRoles(ctx, tx, id, in.RoleIDs); err != nil {
			return err
		}
		if out, err = getUser(ctx, tx, id); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "user.create", EntityType: "user", EntityID: &id, After: out})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.SetETag(c, out.Version)
	httpx.Data(c, http.StatusCreated, out)
}

type UpdateUserRequest struct {
	DisplayName *string      `json:"display_name"`
	RoleIDs     *[]uuid.UUID `json:"role_ids"`
	IsActive    *bool        `json:"is_active"`
}

// @Summary  Ubah nama, role atau status pengguna
// @Tags     users
// @Accept   json
// @Produce  json
// @Param    id       path     string            true "ID pengguna"
// @Param    If-Match header   string            true "Versi"
// @Param    body     body     UpdateUserRequest true "Perubahan"
// @Success  200      {object} object{data=User}
// @Failure  409      {object} httpx.ErrorEnvelope
// @Failure  412      {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/users/{id} [patch]
func (h *handler) updateUser(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	version, err := httpx.IfMatch(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in UpdateUserRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := From(c)
	var out User
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := lockOwners(ctx, tx); err != nil {
			return err
		}
		before, err := getUser(ctx, tx, id)
		if err != nil {
			return err
		}
		if before.Version != version {
			return httpx.VersionMismatch()
		}
		ownersBefore, err := activeOwners(ctx, tx)
		if err != nil {
			return err
		}
		name, active := before.DisplayName, before.IsActive
		if in.DisplayName != nil {
			if name, err = validDisplayName(*in.DisplayName); err != nil {
				return err
			}
		}
		if in.IsActive != nil {
			active = *in.IsActive
		}
		tag, err := tx.Exec(ctx, `UPDATE users SET display_name=$3,is_active=$4,version=version+1,updated_at=now()
			WHERE id=$1 AND version=$2`, id, version, name, active)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return httpx.VersionMismatch()
		}
		if in.RoleIDs != nil {
			if err := setRoles(ctx, tx, id, *in.RoleIDs); err != nil {
				return err
			}
		}
		ownersAfter, err := activeOwners(ctx, tx)
		if err != nil {
			return err
		}
		if ownersBefore > 0 && ownersAfter == 0 {
			return httpx.Conflict("LAST_OWNER", "Owner aktif terakhir tidak bisa dinonaktifkan atau dicabut.")
		}
		if !active {
			if err := revokeSessions(ctx, tx, id, h.d.Clock.Now()); err != nil {
				return err
			}
		}
		if out, err = getUser(ctx, tx, id); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "user.update", EntityType: "user", EntityID: &id, Before: before, After: out})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.SetETag(c, out.Version)
	httpx.Data(c, http.StatusOK, out)
}

func revokeSessions(ctx context.Context, tx pgx.Tx, userID uuid.UUID, now time.Time) error {
	_, err := tx.Exec(ctx, `UPDATE auth_sessions SET revoked_at=$2 WHERE user_id=$1 AND revoked_at IS NULL`, userID, now)
	return err
}

type ResetPasswordRequest struct {
	NewPassword string `json:"new_password"`
}

// @Summary  Set password baru dan cabut semua sesi
// @Tags     users
// @Accept   json
// @Param    id   path string               true "ID pengguna"
// @Param    body body ResetPasswordRequest true "Password baru"
// @Success  204
// @Failure  404 {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/users/{id}/reset-password [post]
func (h *handler) resetPassword(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in ResetPasswordRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	if err := validPassword("new_password", in.NewPassword); err != nil {
		httpx.Fail(c, err)
		return
	}
	hash, err := HashPassword(in.NewPassword)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := From(c)
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE users SET password_hash=$2,version=version+1,updated_at=now() WHERE id=$1`, id, hash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return httpx.NotFound()
		}
		if err := revokeSessions(ctx, tx, id, h.d.Clock.Now()); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "user.reset_password", EntityType: "user", EntityID: &id})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

type Role struct {
	ID          uuid.UUID `json:"id"`
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	Permissions []string  `json:"permissions"`
}

// @Summary  Role dan izinnya
// @Tags     users
// @Produce  json
// @Success  200 {object} object{data=[]Role}
// @Router   /api/v1/roles [get]
func (h *handler) listRoles(c *gin.Context) {
	rows, err := h.d.Pool.Query(c.Request.Context(), `
		SELECT r.id,r.code,r.name, ARRAY(SELECT p.code FROM role_permissions rp JOIN permissions p ON p.id=rp.permission_id
		                                 WHERE rp.role_id=r.id ORDER BY p.code)
		FROM roles r ORDER BY r.code`)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	roles, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Role])
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusOK, roles)
}
