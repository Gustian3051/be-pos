package admin

import (
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/pos/backend/internal/platform/audit"
	"github.com/pos/backend/internal/platform/httpx"
	"time"
)

type Handler struct {
	repo  *Repository
	audit *audit.Logger
}

func NewHandler(r *Repository, a *audit.Logger) *Handler { return &Handler{r, a} }
func (h *Handler) Roles(c *gin.Context) {
	v, e := h.repo.Roles(c, c.GetString("store_id"))
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) Users(c *gin.Context) {
	v, e := h.repo.Users(c, c.GetString("store_id"))
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) CreateUser(c *gin.Context) {
	var in UserInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "pengguna tidak valid"})
		return
	}
	v, e := h.repo.CreateUser(c, c.GetString("store_id"), in)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "user.create", fmt.Sprint(v["id"]), v, "")
	httpx.Created(c, v)
}
func (h *Handler) UpdateUser(c *gin.Context) {
	var in UserUpdate
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "pengguna tidak valid"})
		return
	}
	v, e := h.repo.UpdateUser(c, c.GetString("store_id"), c.Param("id"), in)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "user.update", c.Param("id"), v, "")
	httpx.OK(c, v)
}
func (h *Handler) ResetPassword(c *gin.Context) {
	var in struct {
		Password string `json:"password" binding:"required,min=12,max=128"`
	}
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"password": "minimal 12 karakter"})
		return
	}
	if e := h.repo.ResetPassword(c, c.GetString("store_id"), c.Param("id"), in.Password); e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "user.reset_password", c.Param("id"), map[string]bool{"password_changed": true}, "")
	httpx.NoContent(c)
}
func (h *Handler) Store(c *gin.Context) {
	v, e := h.repo.Store(c, c.GetString("store_id"))
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) UpdateStore(c *gin.Context) {
	var in StoreInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "konfigurasi toko tidak valid"})
		return
	}
	if _, e := time.LoadLocation(in.Timezone); e != nil {
		httpx.Validation(c, map[string]string{"timezone": "zona waktu tidak valid"})
		return
	}
	v, e := h.repo.UpdateStore(c, c.GetString("store_id"), in)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "store.update", c.GetString("store_id"), v, "")
	httpx.OK(c, v)
}
func (h *Handler) RevokeDevice(c *gin.Context) {
	if e := h.repo.RevokeDevice(c, c.GetString("store_id"), c.Param("id")); e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "device.revoke", c.Param("id"), map[string]string{"status": "revoked"}, "")
	httpx.NoContent(c)
}
func (h *Handler) Audit(c *gin.Context) {
	l, o := httpx.Page(c)
	f, t := time.Now().AddDate(0, 0, -30), time.Now().AddDate(0, 0, 1)
	if v, e := time.Parse(time.RFC3339, c.Query("from")); e == nil {
		f = v
	}
	if v, e := time.Parse(time.RFC3339, c.Query("to")); e == nil {
		t = v
	}
	v, e := h.repo.Audit(c, c.GetString("store_id"), c.Query("object_type"), f, t, l, o)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) log(c *gin.Context, action, id string, after any, reason string) {
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), action, "administration", id, nil, after, reason, c.GetString("request_id"))
}
