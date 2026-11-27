package inventory

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/pos/backend/internal/platform/audit"
	"github.com/pos/backend/internal/platform/httpx"
)

type Handler struct {
	repo  *Repository
	audit *audit.Logger
}

func NewHandler(repo *Repository, auditLog *audit.Logger) *Handler {
	return &Handler{repo: repo, audit: auditLog}
}
func (h *Handler) Balances(c *gin.Context) {
	page := httpx.Pagination(c)
	low, _ := strconv.ParseBool(c.Query("low_stock"))
	v, e := h.repo.ListBalances(c, c.GetString("store_id"), c.Query("q"), low, page.Limit+1, page.Offset)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OKPage(c, v, page)
}
func (h *Handler) Card(c *gin.Context) {
	page := httpx.Pagination(c)
	v, e := h.repo.Card(c, c.GetString("store_id"), c.Param("product_id"), page.Limit+1, page.Offset)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OKPage(c, v, page)
}
func (h *Handler) Adjust(c *gin.Context) {
	var in AdjustmentInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "mutasi stok tidak valid"})
		return
	}
	v, e := h.repo.Adjust(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), in)
	if errors.Is(e, ErrNegativeStock) {
		httpx.Fail(c, http.StatusConflict, "insufficient_stock", "stok tidak mencukupi")
		return
	}
	if errors.Is(e, ErrInvalidMovement) {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_stock_movement", "jenis, jumlah, atau batch penyesuaian stok tidak valid")
		return
	}
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), "inventory.adjust", "stock_movement", v.ID, nil, v, in.Reason, c.GetString("request_id"))
	httpx.Created(c, v)
}
func (h *Handler) CreateOpname(c *gin.Context) {
	var in OpnameInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "data stok opname tidak valid"})
		return
	}
	id, e := h.repo.CreateOpname(c, c.GetString("store_id"), c.GetString("user_id"), in.Notes, in.Items)
	if errors.Is(e, ErrInvalidMovement) {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_stock_movement", "produk tidak berstok atau bukan milik toko ini")
		return
	}
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), "opname.create", "stock_opname", id, nil, in, in.Notes, c.GetString("request_id"))
	httpx.Created(c, gin.H{"id": id, "status": "draft"})
}
func (h *Handler) SetOpnameItems(c *gin.Context) {
	var in struct {
		Items []OpnameItemInput `json:"items" binding:"required,min=1,dive"`
	}
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"items": "hasil hitung stok tidak valid"})
		return
	}
	if _, err := uuid.Parse(c.Param("id")); err != nil {
		httpx.Fail(c, http.StatusNotFound, "not_found", "data tidak ditemukan")
		return
	}
	if e := h.repo.SetOpnameItems(c, c.GetString("store_id"), c.Param("id"), in.Items); e != nil {
		if errors.Is(e, ErrInvalidMovement) {
			httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_stock_movement", "jumlah pecahan tidak diizinkan untuk satuan ini")
			return
		}
		httpx.DatabaseError(c, e)
		return
	}
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), "opname.count", "stock_opname", c.Param("id"), nil, in, "", c.GetString("request_id"))
	httpx.OK(c, gin.H{"id": c.Param("id"), "status": "draft"})
}
func (h *Handler) ConfirmOpname(c *gin.Context) {
	e := h.repo.ConfirmOpname(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), c.Param("id"))
	if errors.Is(e, ErrOpnameOutdated) {
		httpx.Fail(c, http.StatusConflict, "opname_outdated", "produk sudah disesuaikan opname lain; isi ulang hasil hitung")
		return
	}
	if errors.Is(e, ErrNegativeStock) {
		httpx.Fail(c, http.StatusConflict, "insufficient_stock", "stok tidak mencukupi untuk menerapkan selisih opname")
		return
	}
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), "opname.confirm", "stock_opname", c.Param("id"), nil, map[string]string{"status": "confirmed"}, "", c.GetString("request_id"))
	httpx.OK(c, gin.H{"id": c.Param("id"), "status": "confirmed"})
}
