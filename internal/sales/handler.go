package sales

import (
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/pos/backend/internal/platform/audit"
	"github.com/pos/backend/internal/platform/httpx"
	"net/http"
	"strings"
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
		case errors.Is(e, ErrBatchExpired):
			httpx.Fail(c, http.StatusConflict, "batch_expired", "stok tersisa sudah kedaluwarsa")
		case errors.Is(e, ErrInvalidBusinessTime):
			httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_business_at", "waktu transaksi di luar rentang yang diizinkan")
		case errors.Is(e, ErrSaleIDConflict):
			httpx.Fail(c, http.StatusConflict, "sale_id_conflict", "ID transaksi sudah dipakai dengan isi berbeda")
		case errors.Is(e, ErrInvalidReference):
			httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_reference", "pelanggan atau sif tidak valid untuk toko ini")
		case errors.Is(e, ErrShiftRequired):
			httpx.Fail(c, http.StatusConflict, "shift_required", "transaksi tunai wajib memakai sif kasir aktif")
		default:
			httpx.DatabaseError(c, e)
		}
		return
	}
	if replayed {
		c.Header("Idempotent-Replayed", "true")
		httpx.Created(c, v)
		return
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
	from, to, ok := period(c)
	if !ok {
		return
	}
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
	if key := c.GetHeader("Idempotency-Key"); key != "" {
		if _, err := uuid.Parse(key); err != nil || in.ID != "" && !strings.EqualFold(in.ID, key) {
			httpx.Fail(c, http.StatusBadRequest, "idempotency_mismatch", "Idempotency-Key harus UUID yang sama dengan id retur")
			return
		}
		in.ID = key
	}
	id, total, replayed, e := h.repo.Return(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), c.Param("id"), in)
	if e != nil {
		if errors.Is(e, ErrInvalidSale) || errors.Is(e, ErrConflict) {
			httpx.Fail(c, http.StatusConflict, "invalid_return", "jumlah atau status retur tidak valid")
			return
		}
		if errors.Is(e, ErrShiftRequired) {
			httpx.Fail(c, http.StatusConflict, "shift_required", "retur tunai wajib memakai sif kasir aktif")
			return
		}
		if errors.Is(e, ErrInvalidReference) {
			httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_reference", "sif tidak valid untuk toko ini")
			return
		}
		httpx.DatabaseError(c, e)
		return
	}
	if replayed {
		c.Header("Idempotent-Replayed", "true")
		h.returnCreated(c, id, total)
		return
	}
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), "sale.return", "sale_return", id, nil, in, in.Reason, c.GetString("request_id"))
	h.returnCreated(c, id, total)
}

// returnCreated memisahkan nilai retur menjadi uang yang diserahkan dan
// pengurang piutang.
func (h *Handler) returnCreated(c *gin.Context, id string, total int64) {
	body := gin.H{"id": id, "total": total}
	if refund, err := h.repo.ReturnRefund(c, c.GetString("store_id"), id); err == nil {
		body["refund_amount"], body["debt_reduction"] = refund, total-refund
	}
	httpx.Created(c, body)
}
func (h *Handler) Void(c *gin.Context) {
	var in VoidInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"reason": "alasan wajib diisi"})
		return
	}
	id, total, e := h.repo.Void(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), c.Param("id"), in)
	if e != nil {
		switch {
		case errors.Is(e, ErrConflict):
			httpx.Fail(c, http.StatusConflict, "invalid_void", "transaksi tidak dapat dibatalkan")
		case errors.Is(e, ErrShiftRequired):
			httpx.Fail(c, http.StatusConflict, "shift_required", "pembatalan transaksi tunai wajib memakai sif kasir aktif")
		case errors.Is(e, ErrDebtHasPayments):
			httpx.Fail(c, http.StatusConflict, "debt_has_payments", "piutang sudah dicicil; gunakan retur, bukan pembatalan")
		default:
			httpx.DatabaseError(c, e)
		}
		return
	}
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), "sale.void", "sale_void", id, nil, in, in.Reason, c.GetString("request_id"))
	httpx.Created(c, gin.H{"id": id, "total": total})
}

// period membaca filter from/to; format salah dijawab 422.
func period(c *gin.Context) (time.Time, time.Time, bool) {
	now := time.Now().UTC()
	from := now.AddDate(0, 0, -30)
	to := now.AddDate(0, 0, 1)
	for name, value := range map[string]*time.Time{"from": &from, "to": &to} {
		raw := c.Query(name)
		if raw == "" {
			continue
		}
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			httpx.Validation(c, map[string]string{name: "gunakan format RFC3339"})
			return from, to, false
		}
		*value = parsed
	}
	return from, to, true
}
