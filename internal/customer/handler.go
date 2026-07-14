package customer

import (
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/pos/backend/internal/platform/audit"
	"github.com/pos/backend/internal/platform/httpx"
	"net/http"
	"strconv"
)

type Handler struct {
	repo  *Repository
	audit *audit.Logger
}

func NewHandler(r *Repository, a *audit.Logger) *Handler { return &Handler{r, a} }
func (h *Handler) List(c *gin.Context) {
	l, o := httpx.Page(c)
	v, e := h.repo.List(c, c.GetString("store_id"), c.Query("q"), l, o)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) Create(c *gin.Context) {
	var in Input
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "pelanggan tidak valid"})
		return
	}
	v, e := h.repo.Create(c, c.GetString("store_id"), in)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "customer.create", v.ID, nil, v, "")
	httpx.Created(c, v)
}
func (h *Handler) Update(c *gin.Context) {
	var in Input
	if c.ShouldBindJSON(&in) != nil || in.Version < 1 {
		httpx.Validation(c, map[string]string{"body": "pelanggan atau versi tidak valid"})
		return
	}
	v, e := h.repo.Update(c, c.GetString("store_id"), c.Param("id"), in)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "customer.update", v.ID, nil, v, "")
	httpx.OK(c, v)
}
func (h *Handler) Receivables(c *gin.Context) {
	l, o := httpx.Page(c)
	overdue, _ := strconv.ParseBool(c.Query("overdue"))
	v, e := h.repo.ListReceivables(c, c.GetString("store_id"), c.Query("status"), overdue, l, o)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) Pay(c *gin.Context) {
	var in PaymentInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "pembayaran tidak valid"})
		return
	}
	v, e := h.repo.Pay(c, c.GetString("store_id"), c.GetString("user_id"), c.Param("id"), in)
	if errors.Is(e, ErrExcessPayment) {
		httpx.Fail(c, http.StatusConflict, "excess_payment", "pembayaran melebihi saldo piutang")
		return
	}
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "receivable.pay", v.ID, nil, v, "")
	httpx.Created(c, v)
}
func (h *Handler) Reminder(c *gin.Context) {
	v, e := h.repo.Reminder(c, c.GetString("store_id"), c.Param("id"))
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) log(c *gin.Context, action, id string, before, after any, reason string) {
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), action, "customer_debt", id, before, after, reason, c.GetString("request_id"))
}
