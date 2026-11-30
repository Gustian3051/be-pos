package cashier

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/idempotency"
	"github.com/pos/backend/internal/platform/num"
)

type handler struct{ d httpx.Deps }

// Register memasang route shift di bawah rg yang sudah terautentikasi.
func Register(rg *gin.RouterGroup, d httpx.Deps) {
	h := &handler{d}
	rg.POST("/cashier/sessions", auth.Require("cashier.open"), h.open)
	rg.GET("/cashier/sessions/current", auth.Require("cashier.open"), h.current)
	rg.GET("/cashier/sessions/open", auth.Require("sales.return", "cash.record", "purchasing.correct"), h.openList)
	rg.GET("/cash-entries", auth.Require("cash.record", "cashier.open", "cashier.emergency_close"), h.listEntries)
	rg.POST("/cash-entries", auth.Require("cash.record"), h.createEntry)
	rg.POST("/cash-entries/:id/reverse", auth.Require("cash.record"), h.reverseEntry)
	rg.GET("/cashier/sessions/:id", auth.Require("cashier.open", "cashier.emergency_close"), h.detail)
	rg.POST("/cashier/sessions/:id/close", auth.Require("cashier.close", "cashier.emergency_close"), h.close)
}

type View struct {
	ID             uuid.UUID  `json:"id"`
	RegisterID     uuid.UUID  `json:"register_id"`
	UserID         uuid.UUID  `json:"user_id"`
	Status         string     `json:"status"`
	OpeningCashRp  num.Money  `json:"opening_cash_rp"`
	ExpectedCashRp num.Money  `json:"expected_cash_rp"`
	ActualCashRp   *num.Money `json:"actual_cash_rp"`
	VarianceRp     *num.Money `json:"variance_rp"`
	CloseNote      *string    `json:"close_note"`
	OpenedAt       time.Time  `json:"opened_at"`
	ClosedAt       *time.Time `json:"closed_at"`
	Version        int64      `json:"version,string"`
}

// ViewQuery juga dipakai laporan shift. Kas ekspektasi shift terbuka dihitung
// dari mutasi; setelah ditutup memakai nilai yang disimpan.
const ViewQuery = `SELECT s.id,s.register_id,s.user_id,s.status,s.opening_cash_rp,
	coalesce(s.expected_cash_rp, (s.opening_cash_rp + coalesce((SELECT sum(CASE m.direction WHEN 'IN' THEN m.amount_rp ELSE -m.amount_rp END)
		FROM cash_movements m WHERE m.cashier_session_id=s.id),0))::bigint),
	s.actual_cash_rp,s.variance_rp,s.close_note,s.opened_at,s.closed_at,s.version
	FROM cashier_sessions s`

func ScanView(row pgx.Row) (v View, err error) {
	err = row.Scan(&v.ID, &v.RegisterID, &v.UserID, &v.Status, &v.OpeningCashRp, &v.ExpectedCashRp,
		&v.ActualCashRp, &v.VarianceRp, &v.CloseNote, &v.OpenedAt, &v.ClosedAt, &v.Version)
	return v, err
}

func readView(ctx context.Context, q db.Querier, id uuid.UUID) (View, error) {
	v, err := ScanView(q.QueryRow(ctx, ViewQuery+` WHERE s.id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return v, httpx.NotFound()
	}
	return v, err
}

type OpenRequest struct {
	RegisterID    uuid.UUID  `json:"register_id"`
	OpeningCashRp *num.Money `json:"opening_cash_rp"`
}

var errAlreadyOpen = httpx.Conflict("SHIFT_ALREADY_OPEN", "Terminal atau kasir ini sudah punya shift terbuka.")

// @Summary  Buka shift
// @Tags     cashier
// @Accept   json
// @Produce  json
// @Param    Idempotency-Key header   string      true "Key"
// @Param    body            body     OpenRequest true "Modal awal"
// @Success  201             {object} object{data=View}
// @Failure  409             {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/cashier/sessions [post]
func (h *handler) open(c *gin.Context) {
	var in OpenRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	actor := auth.From(c)
	request, err := idempotency.FromHTTP(c, actor.UserID, "shift.open", in)
	if err == nil && in.OpeningCashRp == nil {
		err = httpx.Invalid("opening_cash_rp", "wajib diisi")
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	status, body, err := idempotency.Run(ctx, h.d.Pool, request, func(tx pgx.Tx) (idempotency.Result, error) {
		var active bool
		err := tx.QueryRow(ctx, `SELECT is_active FROM registers WHERE id=$1 FOR UPDATE`, in.RegisterID).Scan(&active)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !active) {
			return idempotency.Result{}, httpx.Invalid("register_id", "terminal tidak ada atau nonaktif")
		}
		if err != nil {
			return idempotency.Result{}, err
		}
		id := uuid.New()
		if _, err := tx.Exec(ctx, `INSERT INTO cashier_sessions(id,register_id,user_id,status,opened_at,opening_cash_rp)
			VALUES($1,$2,$3,'OPEN',$4,$5)`, id, in.RegisterID, actor.UserID, h.d.Clock.Now(), *in.OpeningCashRp); err != nil {
			if db.IsUnique(err, "one_open_register", "one_open_cashier") {
				return idempotency.Result{}, errAlreadyOpen
			}
			return idempotency.Result{}, err
		}
		out, err := readView(ctx, tx, id)
		if err != nil {
			return idempotency.Result{}, err
		}
		if err := audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "shift.open", EntityType: "cashier_session", EntityID: &id, After: out}); err != nil {
			return idempotency.Result{}, err
		}
		return idempotency.Result{Status: http.StatusCreated, Body: out, ResourceID: &id}, nil
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	idempotency.Write(c, status, body)
}

// @Summary  Shift terbuka milik sendiri, atau null
// @Tags     cashier
// @Produce  json
// @Success  200 {object} object{data=View}
// @Router   /api/v1/cashier/sessions/current [get]
func (h *handler) current(c *gin.Context) {
	v, err := ScanView(h.d.Pool.QueryRow(c.Request.Context(), ViewQuery+` WHERE s.user_id=$1 AND s.status='OPEN'`, auth.From(c).UserID))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Data(c, http.StatusOK, nil)
		return
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusOK, v)
}

// @Summary  Detail shift (milik sendiri, atau dengan izin tutup darurat)
// @Tags     cashier
// @Produce  json
// @Param    id  path     string true "ID shift"
// @Success  200 {object} object{data=View}
// @Failure  404 {object} httpx.ErrorEnvelope
// @Router   /api/v1/cashier/sessions/{id} [get]
func (h *handler) detail(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	actor := auth.From(c)
	v, err := readView(c.Request.Context(), h.d.Pool, id)
	if err == nil && v.UserID != actor.UserID && !actor.Has("cashier.emergency_close") {
		err = httpx.NotFound()
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusOK, v)
}

type CloseRequest struct {
	ActualCashRp *num.Money `json:"actual_cash_rp"`
	CloseNote    string     `json:"close_note"`
}

// @Summary     Tutup shift
// @Description Catatan wajib bila ada selisih atau saat menutup shift orang lain. Tidak bisa dibuka lagi.
// @Tags        cashier
// @Accept      json
// @Produce     json
// @Param       id              path     string       true "ID shift"
// @Param       Idempotency-Key header   string       true "Key"
// @Param       body            body     CloseRequest true "Kas aktual"
// @Success     200             {object} object{data=View}
// @Failure     409             {object} httpx.ErrorEnvelope
// @Failure     422             {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/cashier/sessions/{id}/close [post]
func (h *handler) close(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in CloseRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	actor := auth.From(c)
	request, err := idempotency.FromHTTP(c, actor.UserID, "shift.close", in)
	if err == nil && in.ActualCashRp == nil {
		err = httpx.Invalid("actual_cash_rp", "wajib diisi")
	}
	var note string
	if err == nil {
		note, err = httpx.OptionalText("close_note", in.CloseNote, 500)
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	status, body, err := idempotency.Run(ctx, h.d.Pool, request, func(tx pgx.Tx) (idempotency.Result, error) {
		s, err := lockSession(ctx, tx, id)
		if err != nil {
			return idempotency.Result{}, err
		}
		emergency := s.UserID != actor.UserID
		if emergency && !actor.Has("cashier.emergency_close") {
			return idempotency.Result{}, httpx.NotFound()
		}
		if s.Status != "OPEN" {
			return idempotency.Result{}, errClosed()
		}
		expected, err := ExpectedCash(ctx, tx, id)
		if err != nil {
			return idempotency.Result{}, err
		}
		variance := *in.ActualCashRp - expected
		if note == "" && (variance != 0 || emergency) {
			return idempotency.Result{}, httpx.Invalid("close_note", "wajib bila ada selisih atau tutup darurat")
		}
		if _, err := tx.Exec(ctx, `UPDATE cashier_sessions SET status='CLOSED',closed_at=$2,expected_cash_rp=$3,actual_cash_rp=$4,
			variance_rp=$5,close_note=NULLIF($6,''),version=version+1 WHERE id=$1`,
			id, h.d.Clock.Now(), expected, *in.ActualCashRp, variance, note); err != nil {
			return idempotency.Result{}, err
		}
		out, err := readView(ctx, tx, id)
		if err != nil {
			return idempotency.Result{}, err
		}
		action := "shift.close"
		if emergency {
			action = "shift.emergency_close"
		}
		if err := audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: action, EntityType: "cashier_session", EntityID: &id, After: out, Reason: note}); err != nil {
			return idempotency.Result{}, err
		}
		return idempotency.Result{Status: http.StatusOK, Body: out, ResourceID: &id}, nil
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	idempotency.Write(c, status, body)
}
