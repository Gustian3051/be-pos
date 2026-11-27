package purchase

import (
	"context"
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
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

func NewHandler(r *Repository, a *audit.Logger) *Handler { return &Handler{r, a} }
func (h *Handler) Suppliers(c *gin.Context) {
	page := httpx.Pagination(c)
	v, e := h.repo.Suppliers(c, c.GetString("store_id"), c.Query("q"), page.Limit+1, page.Offset)
	if e != nil {
		fail(c, e)
		return
	}
	httpx.OKPage(c, v, page)
}
func (h *Handler) CreateSupplier(c *gin.Context) {
	var in SupplierInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "pemasok tidak valid"})
		return
	}
	v, e := h.repo.CreateSupplier(c, c.GetString("store_id"), in)
	if e != nil {
		fail(c, e)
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
		fail(c, e)
		return
	}
	h.log(c, "supplier.update", v.ID, v)
	httpx.OK(c, v)
}
func (h *Handler) DeleteSupplier(c *gin.Context) {
	if e := h.repo.DeleteSupplier(c, c.GetString("store_id"), c.Param("id")); e != nil {
		if errors.Is(e, ErrSupplierInUse) {
			httpx.Fail(c, http.StatusConflict, "supplier_in_use", "pemasok memiliki riwayat pembelian atau masih dipakai produk; nonaktifkan pemasok sebagai gantinya")
			return
		}
		fail(c, e)
		return
	}
	h.log(c, "supplier.delete", c.Param("id"), nil)
	httpx.NoContent(c)
}
func (h *Handler) Create(c *gin.Context) {
	var in CreateInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "pembelian tidak valid"})
		return
	}
	v, e := h.repo.Create(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), in)
	if e != nil {
		if errors.Is(e, ErrShiftRequired) {
			httpx.Fail(c, http.StatusConflict, "shift_required", "pembelian tunai wajib memakai sif kasir aktif")
			return
		}
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_purchase", "pembelian tidak valid")
		return
	}
	h.log(c, "purchase.create", v.ID, v)
	httpx.Created(c, v)
}
func (h *Handler) List(c *gin.Context) {
	page := httpx.Pagination(c)
	v, e := h.repo.List(c, c.GetString("store_id"), c.Query("status"), page.Limit+1, page.Offset)
	if e != nil {
		fail(c, e)
		return
	}
	httpx.OKPage(c, v, page)
}
func (h *Handler) Get(c *gin.Context) {
	v, e := h.repo.Get(c, c.GetString("store_id"), c.Param("id"))
	if e != nil {
		fail(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) Receive(c *gin.Context) {
	var in ReceiveInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "isi minimal satu barang yang diterima dan catatan maksimal 500 karakter"})
		return
	}
	v, e := h.repo.Receive(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), c.Param("id"), in)
	if e != nil {
		if errors.Is(e, ErrInvalidPurchase) {
			httpx.Fail(c, http.StatusConflict, "invalid_purchase_receive", "pembelian tidak dapat diterima sebagian; periksa sisa jumlah barang dan status pembelian")
			return
		}
		fail(c, e)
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
	if e := h.repo.PayPayable(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), c.Param("id"), in); e != nil {
		if errors.Is(e, ErrShiftRequired) {
			httpx.Fail(c, http.StatusConflict, "shift_required", "pembayaran utang tunai wajib memakai sif kasir aktif")
			return
		}
		if errors.Is(e, ErrInvalidDebt) {
			httpx.Fail(c, http.StatusConflict, "invalid_payment", "pembayaran melebihi saldo atau hutang sudah lunas")
			return
		}
		fail(c, e)
		return
	}
	h.log(c, "payable.pay", c.Param("id"), in)
	httpx.Created(c, gin.H{"status": "recorded"})
}

func (h *Handler) Payables(c *gin.Context) {
	page := httpx.Pagination(c)
	status := debtStatus(c.Query("status"))
	values, err := h.repo.Payables(c, c.GetString("store_id"), status, c.Query("q"), c.Query("overdue") == "true", page.Limit+1, page.Offset)
	if err != nil {
		fail(c, err)
		return
	}
	httpx.OKPage(c, values, page)
}

func (h *Handler) CreateManualPayable(c *gin.Context) {
	input, ok := bindManualDebt(c)
	if !ok {
		return
	}
	value, err := h.repo.CreateManualPayable(c, c.GetString("store_id"), c.GetString("user_id"), input)
	if errors.Is(err, ErrInvalidDebt) {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_supplier_debt", "pemasok tidak aktif atau data hutang tidak valid")
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	h.log(c, "payable.manual.create", value.ID, value)
	httpx.Created(c, value)
}

func (h *Handler) SupplierReceivables(c *gin.Context) {
	page := httpx.Pagination(c)
	status := debtStatus(c.Query("status"))
	values, err := h.repo.SupplierReceivables(c, c.GetString("store_id"), status, c.Query("q"), c.Query("overdue") == "true", page.Limit+1, page.Offset)
	if err != nil {
		fail(c, err)
		return
	}
	httpx.OKPage(c, values, page)
}

func (h *Handler) CreateSupplierReceivable(c *gin.Context) {
	input, ok := bindManualDebt(c)
	if !ok {
		return
	}
	value, err := h.repo.CreateSupplierReceivable(c, c.GetString("store_id"), c.GetString("user_id"), input)
	if errors.Is(err, ErrInvalidDebt) {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_supplier_receivable", "pemasok tidak aktif atau data piutang tidak valid")
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	h.log(c, "supplier_receivable.manual.create", value.ID, value)
	httpx.Created(c, value)
}

func (h *Handler) PaySupplierReceivable(c *gin.Context) {
	var input PayInput
	if c.ShouldBindJSON(&input) != nil {
		httpx.Validation(c, map[string]string{"body": "penerimaan cicilan tidak valid"})
		return
	}
	if err := h.repo.PaySupplierReceivable(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), c.Param("id"), input); err != nil {
		if errors.Is(err, ErrShiftRequired) {
			httpx.Fail(c, http.StatusConflict, "shift_required", "penerimaan tunai wajib memakai sif kasir aktif")
			return
		}
		if errors.Is(err, ErrInvalidDebt) {
			httpx.Fail(c, http.StatusConflict, "invalid_payment", "penerimaan melebihi saldo piutang atau data tidak valid")
			return
		}
		fail(c, err)
		return
	}
	h.log(c, "supplier_receivable.pay", c.Param("id"), input)
	httpx.Created(c, gin.H{"status": "recorded"})
}

func (h *Handler) PayablePayments(c *gin.Context) {
	values, err := h.repo.DebtPayments(c, c.GetString("store_id"), c.Param("id"), false)
	if err != nil {
		fail(c, err)
		return
	}
	httpx.OK(c, values)
}

func (h *Handler) SupplierReceivablePayments(c *gin.Context) {
	values, err := h.repo.DebtPayments(c, c.GetString("store_id"), c.Param("id"), true)
	if err != nil {
		fail(c, err)
		return
	}
	httpx.OK(c, values)
}

func (h *Handler) DebtSummary(c *gin.Context) {
	value, err := h.repo.DebtSummary(c, c.GetString("store_id"))
	if err != nil {
		fail(c, err)
		return
	}
	httpx.OK(c, value)
}

func debtStatus(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "open" || value == "paid" || value == "cancelled" {
		return value
	}
	return ""
}

func bindManualDebt(c *gin.Context) (ManualDebtInput, bool) {
	var request struct {
		SupplierID      string `json:"supplier_id" binding:"required,uuid"`
		Amount          int64  `json:"amount" binding:"required,gt=0"`
		DueDate         string `json:"due_date"`
		ReferenceNumber string `json:"reference_number" binding:"max=128"`
		Description     string `json:"description" binding:"required,min=3,max=500"`
	}
	if c.ShouldBindJSON(&request) != nil {
		httpx.Validation(c, map[string]string{"body": "data hutang atau piutang pemasok tidak valid"})
		return ManualDebtInput{}, false
	}
	var dueDate *time.Time
	if strings.TrimSpace(request.DueDate) != "" {
		parsed, err := time.Parse("2006-01-02", strings.TrimSpace(request.DueDate))
		if err != nil {
			httpx.Validation(c, map[string]string{"due_date": "tanggal jatuh tempo harus valid"})
			return ManualDebtInput{}, false
		}
		dueDate = &parsed
	}
	return ManualDebtInput{
		SupplierID: request.SupplierID, Amount: request.Amount, DueDate: dueDate,
		ReferenceNumber: strings.TrimSpace(request.ReferenceNumber), Description: strings.TrimSpace(request.Description),
	}, true
}
func (h *Handler) Suggestions(c *gin.Context) {
	page := httpx.Pagination(c)
	v, e := h.repo.Suggestions(c, c.GetString("store_id"), page.Limit+1, page.Offset)
	if e != nil {
		fail(c, e)
		return
	}
	httpx.OKPage(c, v, page)
}
func (h *Handler) Return(c *gin.Context) {
	var in ReturnInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "retur pembelian tidak valid"})
		return
	}
	id, total, e := h.repo.Return(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), c.Param("id"), in)
	if e != nil {
		if errors.Is(e, ErrShiftRequired) {
			httpx.Fail(c, http.StatusConflict, "shift_required", "retur tunai wajib memakai sif kasir aktif")
			return
		}
		if errors.Is(e, ErrInvalidPurchase) || errors.Is(e, ErrInsufficientStock) {
			httpx.Fail(c, http.StatusConflict, "invalid_purchase_return", "retur melebihi pembelian, stok, atau saldo kewajiban")
			return
		}
		fail(c, e)
		return
	}
	h.log(c, "purchase.return", id, in)
	body := gin.H{"id": id, "total": total}
	if refund, err := h.repo.ReturnRefund(c, c.GetString("store_id"), id); err == nil {
		body["refund_amount"], body["debt_reduction"] = refund, total-refund
	}
	httpx.Created(c, body)
}
func (h *Handler) log(c *gin.Context, action, id string, after any) {
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), action, "purchase", id, nil, after, "", c.GetString("request_id"))
}

// fail memetakan referensi lintas toko ke 422; selain itu galat database biasa.
func fail(c *gin.Context, err error) {
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		httpx.Fail(c, http.StatusConflict, "already_exists", "kode atau nomor sudah digunakan")
		return
	case errors.Is(err, ErrVersionConflict):
		httpx.Fail(c, http.StatusConflict, "version_conflict", "data sudah berubah; muat ulang sebelum menyimpan")
		return
	case errors.Is(err, ErrOrderState):
		httpx.Fail(c, http.StatusConflict, "invalid_purchase_state", "pesanan pembelian tidak dapat diubah pada status atau pembayaran saat ini")
		return
	}
	if errors.Is(err, ErrInvalidReference) {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_reference", "pemasok atau sif tidak valid untuk toko ini")
		return
	}
	httpx.DatabaseError(c, err)
}

func (h *Handler) Cancel(c *gin.Context) { h.finishOrder(c, "cancel", h.repo.Cancel) }
func (h *Handler) Close(c *gin.Context)  { h.finishOrder(c, "close", h.repo.Close) }

func (h *Handler) finishOrder(c *gin.Context, action string, run func(context.Context, string, string) error) {
	if err := run(c, c.GetString("store_id"), c.Param("id")); err != nil {
		fail(c, err)
		return
	}
	h.log(c, "purchase."+action, c.Param("id"), nil)
	httpx.OK(c, gin.H{"id": c.Param("id")})
}
