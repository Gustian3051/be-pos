package admin

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/pos/backend/internal/platform/audit"
	"github.com/pos/backend/internal/platform/httpx"
)

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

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
	page := httpx.Pagination(c)
	v, e := h.repo.Users(c, c.GetString("store_id"), c.Query("q"), page.Limit+1, page.Offset)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OKPage(c, v, page)
}
func (h *Handler) CreateUser(c *gin.Context) {
	in, ok := bindUserInput(c)
	if !ok {
		return
	}
	v, e := h.repo.CreateUser(c, c.GetString("store_id"), in)
	if e != nil {
		handleUserWriteError(c, e)
		return
	}
	h.log(c, "user.create", fmt.Sprint(v["id"]), v, "")
	httpx.Created(c, v)
}
func (h *Handler) UpdateUser(c *gin.Context) {
	in, ok := bindUserUpdate(c)
	if !ok {
		return
	}
	before, _ := h.repo.User(c, c.GetString("store_id"), c.Param("id"))
	v, e := h.repo.UpdateUser(c, c.GetString("store_id"), c.GetString("user_id"), c.Param("id"), in)
	if e != nil {
		handleUserWriteError(c, e)
		return
	}
	h.change(c, "user.update", c.Param("id"), before, v, "")
	httpx.OK(c, v)
}

func handleUserWriteError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrRoleNotFound):
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_role", "hak akses tidak tersedia pada toko ini")
	case errors.Is(err, ErrUsernameExists):
		httpx.Fail(c, http.StatusConflict, "username_exists", "nama pengguna sudah digunakan; gunakan nama lain")
	case errors.Is(err, ErrUserVersionConflict):
		httpx.Fail(c, http.StatusConflict, "user_version_conflict", "data pengguna sudah berubah; muat ulang halaman sebelum menyimpan kembali")
	case errors.Is(err, ErrCannotDisableSelf):
		httpx.Fail(c, http.StatusConflict, "cannot_disable_self", "akun yang sedang digunakan tidak dapat dinonaktifkan atau dikunci")
	case errors.Is(err, ErrLastOwner):
		httpx.Fail(c, http.StatusConflict, "last_owner_required", "toko harus memiliki minimal satu akun pemilik yang aktif")
	case errors.Is(err, ErrLinkedEmployeeOwnerRole):
		httpx.Fail(c, http.StatusConflict, "linked_employee_owner_role", "akun yang sudah menjadi akun karyawan tidak dapat diubah menjadi pemilik; lepaskan data karyawan terlebih dahulu")
	default:
		httpx.DatabaseError(c, err)
	}
}

func bindUserInput(c *gin.Context) (UserInput, bool) {
	var input UserInput
	if err := c.ShouldBindJSON(&input); err != nil {
		httpx.Validation(c, map[string]string{"body": "format JSON atau tipe data pengguna tidak valid"})
		return UserInput{}, false
	}

	input.RoleID = strings.TrimSpace(input.RoleID)
	input.Username = strings.TrimSpace(input.Username)
	input.FullName = strings.TrimSpace(input.FullName)
	fields := validateUserFields(input.RoleID, input.FullName)
	if utf8.RuneCountInString(input.Username) < 3 || utf8.RuneCountInString(input.Username) > 80 {
		fields["username"] = "nama pengguna harus terdiri dari 3 sampai 80 karakter"
	} else if !usernamePattern.MatchString(input.Username) {
		fields["username"] = "nama pengguna hanya boleh berisi huruf, angka, titik, garis bawah, atau tanda hubung"
	}
	if utf8.RuneCountInString(input.Password) < 12 || len(input.Password) > 72 {
		fields["password"] = "kata sandi minimal 12 karakter dan maksimal 72 byte"
	}
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return UserInput{}, false
	}
	return input, true
}

func bindUserUpdate(c *gin.Context) (UserUpdate, bool) {
	var input UserUpdate
	if err := c.ShouldBindJSON(&input); err != nil {
		httpx.Validation(c, map[string]string{"body": "format JSON atau tipe data pengguna tidak valid"})
		return UserUpdate{}, false
	}

	input.RoleID = strings.TrimSpace(input.RoleID)
	input.FullName = strings.TrimSpace(input.FullName)
	input.Status = strings.ToLower(strings.TrimSpace(input.Status))
	fields := validateUserFields(input.RoleID, input.FullName)
	if input.Status != "active" && input.Status != "inactive" && input.Status != "locked" {
		fields["status"] = "status akses tidak valid"
	}
	if input.Version < 1 {
		fields["version"] = "versi data tidak valid; muat ulang halaman"
	}
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return UserUpdate{}, false
	}
	return input, true
}

func validateUserFields(roleID, fullName string) map[string]string {
	fields := make(map[string]string)
	if _, err := uuid.Parse(roleID); err != nil {
		fields["role_id"] = "hak akses yang dipilih tidak valid"
	}
	if fullName == "" {
		fields["full_name"] = "nama lengkap wajib diisi"
	} else if utf8.RuneCountInString(fullName) > 150 {
		fields["full_name"] = "nama lengkap maksimal 150 karakter"
	}
	return fields
}

func (h *Handler) ResetPassword(c *gin.Context) {
	var in struct {
		Password string `json:"password" binding:"required,min=12"`
	}
	if c.ShouldBindJSON(&in) != nil || len(in.Password) > 72 {
		httpx.Validation(c, map[string]string{"password": "minimal 12 karakter dan maksimal 72 byte"})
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
	in, loadErr := h.repo.StoreSettings(c, c.GetString("store_id"))
	before := in
	if loadErr != nil {
		httpx.DatabaseError(c, loadErr)
		return
	}
	if _, err := httpx.BindMerged(c, &in); err != nil {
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
	h.change(c, "store.update", c.GetString("store_id"), before, v, "")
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
func (h *Handler) ApproveDevice(c *gin.Context) {
	if _, err := uuid.Parse(c.Param("id")); err != nil {
		httpx.Fail(c, http.StatusNotFound, "not_found", "data tidak ditemukan")
		return
	}
	if e := h.repo.ApproveDevice(c, c.GetString("store_id"), c.Param("id")); e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "device.approve", c.Param("id"), map[string]string{"status": "active"}, "")
	httpx.NoContent(c)
}
func (h *Handler) RestoreDevice(c *gin.Context) {
	if e := h.repo.RestoreDevice(c, c.GetString("store_id"), c.Param("id")); e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "device.restore", c.Param("id"), map[string]string{"status": "active"}, "")
	httpx.NoContent(c)
}
func (h *Handler) Audit(c *gin.Context) {
	page := httpx.Pagination(c)
	f, t := time.Now().AddDate(0, 0, -30), time.Now().AddDate(0, 0, 1)
	for name, value := range map[string]*time.Time{"from": &f, "to": &t} {
		raw := c.Query(name)
		if raw == "" {
			continue
		}
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			httpx.Validation(c, map[string]string{name: "gunakan format RFC3339"})
			return
		}
		*value = parsed
	}
	v, e := h.repo.Audit(c, c.GetString("store_id"), c.Query("object_type"), f, t, page.Limit+1, page.Offset)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OKPage(c, v, page)
}
func (h *Handler) log(c *gin.Context, action, id string, after any, reason string) {
	h.change(c, action, id, nil, after, reason)
}

func (h *Handler) change(c *gin.Context, action, id string, before, after any, reason string) {
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), action, "administration", id, before, after, reason, c.GetString("request_id"))
}
