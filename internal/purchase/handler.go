package purchase

import (
	"github.com/gin-gonic/gin"
	"github.com/pos/backend/internal/platform/audit"
	"github.com/pos/backend/internal/platform/httpx"
	"net/http"
	"time"
)

type Handler struct {
	repo  *Repository
	audit *audit.Logger
}

func NewHandler(r *Repository, a *audit.Logger) *Handler { return &Handler{r, a} }
func (h *Handler) Suppliers(c *gin.Context) {
	l, o := httpx.Page(c)
	v, e := h.repo.Suppliers(c, c.GetString("store_id"), c.Query("q"), l, o)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) CreateSupplier(c *gin.Context) {
	var in SupplierInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "pemasok tidak valid"})
		return
	}
	v, e := h.repo.CreateSupplier(c, c.GetString("store_id"), in)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "supplier.create", v.ID, v)
	httpx.Created(c, v)
}
func (h *Handler) UpdateSupplier(c *gin.Context) {
	var in SupplierInput
	if c.ShouldBindJSON(&in) != nil || in.Version < 1 {
		httpx.Validation(c, map[string]string{"body": "pemasok atau versi tidak valid"})
		return
	}
	v, e := h.repo.UpdateSupplier(c, c.GetString("store_id"), c.Param("id"), in)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "supplier.update", v.ID, v)
	httpx.OK(c, v)
}
func (h *Handler) Create(c *gin.Context) {
	var in CreateInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "pembelian tidak valid"})
		return
	}
	v, e := h.repo.Create(c, c.GetString("store_id"), c.GetString("user_id"), in)
	if e != nil {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_purchase", "pembelian tidak valid")
		return
	}
	h.log(c, "purchase.create", v.ID, v)
	httpx.Created(c, v)
}
func (h *Handler) List(c *gin.Context) {
	l, o := httpx.Page(c)
	v, e := h.repo.List(c, c.GetString("store_id"), c.Query("status"), l, o)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) Receive(c *gin.Context) {
	var in struct {
		DueDate *time.Time `json:"due_date"`
	}
	_ = c.ShouldBindJSON(&in)
	v, e := h.repo.Receive(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), c.Param("id"), in.DueDate)
	if e != nil {
		httpx.Fail(c, http.StatusConflict, "invalid_purchase_status", "pembelian tidak dapat diterima")
		return
	}
	h.log(c, "purchase.receive", v.ID, v)
	httpx.OK(c, v)
}
func (h *Handler) Pay(c *gin.Context) {
	var in PayInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "pembayaran tidak valid"})
		return
	}
	if e := h.repo.PayPayable(c, c.GetString("store_id"), c.GetString("user_id"), c.Param("id"), in); e != nil {
		httpx.Fail(c, http.StatusConflict, "invalid_payment", "pembayaran melebihi saldo atau tidak valid")
		return
	}
	h.log(c, "payable.pay", c.Param("id"), in)
	httpx.Created(c, gin.H{"status": "recorded"})
}
func (h *Handler) Suggestions(c *gin.Context) {
	v, e := h.repo.Suggestions(c, c.GetString("store_id"))
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) Return(c *gin.Context) {
	var in ReturnInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "retur pembelian tidak valid"})
		return
	}
	id, total, e := h.repo.Return(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), c.Param("id"), in)
	if e != nil {
		httpx.Fail(c, http.StatusConflict, "invalid_purchase_return", "retur melebihi pembelian, stok, atau saldo kewajiban")
		return
	}
	h.log(c, "purchase.return", id, in)
	httpx.Created(c, gin.H{"id": id, "total": total})
}
func (h *Handler) log(c *gin.Context, action, id string, after any) {
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), action, "purchase", id, nil, after, "", c.GetString("request_id"))
}
