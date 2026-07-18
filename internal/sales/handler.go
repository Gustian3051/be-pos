package sales

import (
	"errors"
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

func NewHandler(repo *Repository, auditLog *audit.Logger) *Handler {
	return &Handler{repo: repo, audit: auditLog}
}
func (h *Handler) Create(c *gin.Context) {
	var in CreateInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "transaksi tidak valid"})
		return
	}
	role := c.GetString("role")
	in.Approved = role == "owner" || role == "supervisor"
	idempotency := c.GetHeader("Idempotency-Key")
	if idempotency != "" && idempotency != in.ID {
		httpx.Fail(c, http.StatusBadRequest, "idempotency_mismatch", "Idempotency-Key harus sama dengan id transaksi")
		return
	}
	v, replayed, e := h.repo.Create(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), in)
	if e != nil {
		switch {
		case errors.Is(e, ErrInsufficientStock):
			httpx.Fail(c, http.StatusConflict, "insufficient_stock", "stok tidak mencukupi")
		case errors.Is(e, ErrPaymentMismatch):
			httpx.Fail(c, http.StatusUnprocessableEntity, "payment_mismatch", "jumlah pembayaran tidak sama dengan total")
		case errors.Is(e, ErrApprovalRequired):
			httpx.Fail(c, http.StatusForbidden, "approval_required", "transaksi membutuhkan persetujuan supervisor")
		case errors.Is(e, ErrInvalidSale):
			httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_sale", "produk, resep, jumlah, atau pembayaran transaksi tidak valid")
		case errors.Is(e, ErrShiftRequired):
			httpx.Fail(c, http.StatusConflict, "shift_required", "transaksi tunai wajib memakai sif kasir aktif")
		default:
			httpx.DatabaseError(c, e)
		}
		return
	}
	if replayed {
		c.Header("Idempotent-Replayed", "true")
	}
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), "sale.create", "sale", v.Sale.ID, nil, v.Sale, "", c.GetString("request_id"))
	httpx.Created(c, v)
}
func (h *Handler) Get(c *gin.Context) {
	v, e := h.repo.Get(c, c.GetString("store_id"), c.Param("id"))
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) Receipt(c *gin.Context) {
	v, e := h.repo.Receipt(c, c.GetString("store_id"), c.Param("id"))
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) List(c *gin.Context) {
	page := httpx.Pagination(c)
	from, to := period(c)
	v, e := h.repo.List(c, c.GetString("store_id"), c.Query("q"), from, to, page.Limit+1, page.Offset)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OKPage(c, v, page)
}
func (h *Handler) Return(c *gin.Context) {
	var in ReturnInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "data retur tidak valid"})
		return
	}
	id, total, e := h.repo.Return(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), c.Param("id"), in)
	if e != nil {
		if errors.Is(e, ErrInvalidSale) || errors.Is(e, ErrConflict) {
			httpx.Fail(c, http.StatusConflict, "invalid_return", "jumlah atau status retur tidak valid")
			return
		}
		if errors.Is(e, ErrShiftRequired) {
			httpx.Fail(c, http.StatusConflict, "shift_required", "retur tunai wajib memakai sif kasir aktif")
			return
		}
		httpx.DatabaseError(c, e)
		return
	}
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), "sale.return", "sale_return", id, nil, in, in.Reason, c.GetString("request_id"))
	httpx.Created(c, gin.H{"id": id, "total": total})
}
func (h *Handler) Void(c *gin.Context) {
	var in VoidInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"reason": "alasan wajib diisi"})
		return
	}
	id, total, e := h.repo.Void(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), c.Param("id"), in.Reason)
	if e != nil {
		httpx.Fail(c, http.StatusConflict, "invalid_void", "transaksi tidak dapat dibatalkan")
		return
	}
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), "sale.void", "sale_void", id, nil, in, in.Reason, c.GetString("request_id"))
	httpx.Created(c, gin.H{"id": id, "total": total})
}
func period(c *gin.Context) (time.Time, time.Time) {
	now := time.Now().UTC()
	from := now.AddDate(0, 0, -30)
	to := now.AddDate(0, 0, 1)
	if v, e := time.Parse(time.RFC3339, c.Query("from")); e == nil {
		from = v
	}
	if v, e := time.Parse(time.RFC3339, c.Query("to")); e == nil {
		to = v
	}
	return from, to
}
