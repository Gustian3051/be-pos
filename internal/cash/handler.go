package cash

import (
	"github.com/gin-gonic/gin"
	"github.com/pos/backend/internal/platform/audit"
	"github.com/pos/backend/internal/platform/httpx"
	"net/http"
)

type Handler struct {
	repo  *Repository
	audit *audit.Logger
}

func NewHandler(r *Repository, a *audit.Logger) *Handler { return &Handler{r, a} }
func (h *Handler) Open(c *gin.Context) {
	var in OpenInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "saldo awal tidak valid"})
		return
	}
	v, e := h.repo.Open(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), in.OpeningAmount)
	if e != nil {
		httpx.Fail(c, http.StatusConflict, "shift_already_open", "perangkat sudah memiliki sif aktif")
		return
	}
	h.log(c, "shift.open", v.ID, v, "")
	httpx.Created(c, v)
}
func (h *Handler) Current(c *gin.Context) {
	v, e := h.repo.Current(c, c.GetString("store_id"), c.GetString("device_id"))
	if e != nil {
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
	v, e := h.repo.Close(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), c.Param("id"), in.ActualAmount)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "shift.close", v.ID, v, in.Notes)
	httpx.OK(c, v)
}
func (h *Handler) Movement(c *gin.Context) {
	var in MovementInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "mutasi kas tidak valid"})
		return
	}
	v, e := h.repo.AddMovement(c, c.GetString("store_id"), c.GetString("user_id"), in)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "cash_movement.create", v.ID, v, in.Notes)
	httpx.Created(c, v)
}
func (h *Handler) log(c *gin.Context, action, id string, after any, reason string) {
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), action, "cash", id, nil, after, reason, c.GetString("request_id"))
}
