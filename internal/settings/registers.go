package settings

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
)

type RegisterTerminal struct {
	ID       uuid.UUID `json:"id"`
	Code     string    `json:"code"`
	Name     string    `json:"name"`
	IsActive bool      `json:"is_active"`
	Version  int64     `json:"version,string"`
}

const registerQuery = `SELECT t.id,t.code,t.name,t.is_active,t.version FROM registers t`

func scanRegister(row pgx.Row) (RegisterTerminal, error) {
	var r RegisterTerminal
	err := row.Scan(&r.ID, &r.Code, &r.Name, &r.IsActive, &r.Version)
	return r, err
}

func readRegister(ctx context.Context, q db.Querier, id uuid.UUID, suffix string) (RegisterTerminal, error) {
	r, err := scanRegister(q.QueryRow(ctx, registerQuery+` WHERE t.id=$1`+suffix, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return r, httpx.NotFound()
	}
	return r, err
}

func (r *RegisterTerminal) normalize() (err error) {
	if r.Code, err = httpx.Text("code", strings.ToUpper(r.Code), 20); err != nil {
		return err
	}
	r.Name, err = httpx.Text("name", r.Name, 80)
	return err
}

func duplicateRegister(err error) error {
	if db.IsUnique(err, "registers_code_key") {
		return httpx.Conflict("DUPLICATE_CODE", "Kode terminal sudah dipakai.")
	}
	return err
}

// @Summary  Daftar terminal kasir
// @Tags     registers
// @Produce  json
// @Param    cursor query    string false "Cursor"
// @Param    limit  query    int    false "1-100"
// @Success  200    {object} object{data=[]RegisterTerminal,meta=httpx.Meta}
// @Router   /api/v1/registers [get]
func (h *handler) listRegisters(c *gin.Context) {
	db.ListByName(c, h.d.Pool, registerQuery, &db.Filter{}, scanRegister,
		func(r RegisterTerminal) (string, uuid.UUID) { return r.Name, r.ID })
}

type CreateRegisterRequest struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	IsActive *bool  `json:"is_active"`
}

// @Summary  Tambah terminal
// @Tags     registers
// @Accept   json
// @Produce  json
// @Param    body body     CreateRegisterRequest true "Terminal"
// @Success  201  {object} object{data=RegisterTerminal}
// @Failure  409  {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/registers [post]
func (h *handler) createRegister(c *gin.Context) {
	var in CreateRegisterRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	r := RegisterTerminal{ID: uuid.New(), Code: in.Code, Name: in.Name, IsActive: in.IsActive == nil || *in.IsActive, Version: 1}
	if err := r.normalize(); err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := auth.From(c)
	err := db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO registers(id,code,name,is_active) VALUES($1,$2,$3,$4)`, r.ID, r.Code, r.Name, r.IsActive); err != nil {
			return duplicateRegister(err)
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "register.create", EntityType: "register", EntityID: &r.ID, After: r})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.SetETag(c, r.Version)
	httpx.Data(c, http.StatusCreated, r)
}

type PatchRegisterRequest struct {
	Code     *string `json:"code"`
	Name     *string `json:"name"`
	IsActive *bool   `json:"is_active"`
}

// @Summary  Ubah terminal
// @Tags     registers
// @Accept   json
// @Produce  json
// @Param    id       path     string               true "ID"
// @Param    If-Match header   string               true "Versi"
// @Param    body     body     PatchRegisterRequest true "Perubahan"
// @Success  200      {object} object{data=RegisterTerminal}
// @Failure  409      {object} httpx.ErrorEnvelope
// @Failure  412      {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/registers/{id} [patch]
func (h *handler) patchRegister(c *gin.Context) {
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
	var in PatchRegisterRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := auth.From(c)
	var out RegisterTerminal
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		before, err := readRegister(ctx, tx, id, " FOR UPDATE")
		if err != nil {
			return err
		}
		if before.Version != version {
			return httpx.VersionMismatch()
		}
		next := before
		if in.Code != nil {
			next.Code = *in.Code
		}
		if in.Name != nil {
			next.Name = *in.Name
		}
		if in.IsActive != nil {
			next.IsActive = *in.IsActive
		}
		if err := next.normalize(); err != nil {
			return err
		}
		if before.IsActive && !next.IsActive {
			var open bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cashier_sessions WHERE register_id=$1 AND status='OPEN')`, id).Scan(&open); err != nil {
				return err
			}
			if open {
				return httpx.Conflict("SHIFT_ALREADY_OPEN", "Terminal masih punya shift terbuka.")
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE registers SET code=$2,name=$3,is_active=$4,version=version+1 WHERE id=$1`,
			id, next.Code, next.Name, next.IsActive); err != nil {
			return duplicateRegister(err)
		}
		next.Version++
		out = next
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "register.update", EntityType: "register", EntityID: &id, Before: before, After: out})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.SetETag(c, out.Version)
	httpx.Data(c, http.StatusOK, out)
}
