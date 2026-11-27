package cash

import (
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/pos/backend/internal/platform/audit"
	"github.com/pos/backend/internal/platform/httpx"
)

type Handler struct {
	repo  *Repository
	audit *audit.Logger
	log   *slog.Logger
}

func NewHandler(r *Repository, a *audit.Logger, log *slog.Logger) *Handler {
	return &Handler{repo: r, audit: a, log: log}
}

var movementDirections = map[string]string{"income": "in", "capital": "in", "expense": "out", "owner_draw": "out"}

func (h *Handler) Open(c *gin.Context) {
	var in OpenInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "saldo awal tidak valid"})
		return
	}
	v, e := h.repo.Open(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), *in.OpeningAmount)
	if e != nil {
		var pgErr *pgconn.PgError
		if errors.As(e, &pgErr) && pgErr.Code == "23505" {
			httpx.Fail(c, http.StatusConflict, "shift_already_open", "perangkat sudah memiliki sif aktif")
			return
		}
		h.logDatabaseError(c, "shift.open", e)
		httpx.DatabaseError(c, e)
		return
	}
	h.logAudit(c, "shift.open", v.ID, v, "")
	httpx.Created(c, v)
}

func (h *Handler) Current(c *gin.Context) {
	v, e := h.repo.Current(c, c.GetString("store_id"), c.GetString("device_id"))
	if e != nil {
		h.logDatabaseError(c, "shift.current", e)
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}

func (h *Handler) Close(c *gin.Context) {
	var in CloseInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "jumlah kas fisik tidak valid"})
		return
	}
	v, e := h.repo.Close(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), c.Param("id"), *in.ActualAmount)
	if e != nil {
		h.logDatabaseError(c, "shift.close", e)
		httpx.DatabaseError(c, e)
		return
	}
	h.logAudit(c, "shift.close", v.ID, v, in.Notes)
	httpx.OK(c, v)
}

func (h *Handler) Movement(c *gin.Context) {
	var in MovementInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "mutasi kas tidak valid"})
		return
	}
	// Arah mengikuti jenis; hanya koreksi yang bisa dua arah.
	if want := movementDirections[in.MovementType]; want != "" && want != in.Direction {
		httpx.Validation(c, map[string]string{"direction": "arah kas tidak sesuai dengan jenis mutasi"})
		return
	}
	v, e := h.repo.AddMovement(c, c.GetString("store_id"), c.GetString("user_id"), in)
	if e != nil {
		switch {
		case errors.Is(e, ErrShiftRequired):
			httpx.Validation(c, map[string]string{"shift_id": "sif aktif wajib dipilih untuk sumber dana kasir"})
		case errors.Is(e, ErrShiftNotOpen):
			httpx.Fail(c, http.StatusConflict, "shift_not_open", "sif tidak aktif atau bukan milik toko ini")
		default:
			h.logDatabaseError(c, "cash_movement.create", e)
			httpx.DatabaseError(c, e)
		}
		return
	}
	h.logAudit(c, "cash_movement.create", v.ID, v, in.Notes)
	httpx.Created(c, v)
}

func (h *Handler) logAudit(c *gin.Context, action, id string, after any, reason string) {
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), action, "cash", id, nil, after, reason, c.GetString("request_id"))
}

func (h *Handler) logDatabaseError(c *gin.Context, operation string, err error) {
	if h.log == nil {
		return
	}
	h.log.Error("cash_database_error",
		"request_id", c.GetString("request_id"),
		"operation", operation,
		"store_id", c.GetString("store_id"),
		"user_id", c.GetString("user_id"),
		"error", err,
	)
}
