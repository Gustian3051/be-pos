package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/pos/backend/internal/business"
	"github.com/pos/backend/internal/platform/audit"
	"github.com/pos/backend/internal/platform/httpx"
)

type Handler struct {
	service *Service
	repo    *Repository
	audit   *audit.Logger
}

func NewHandler(service *Service, repo *Repository, audit *audit.Logger) *Handler {
	return &Handler{service: service, repo: repo, audit: audit}
}

func (h *Handler) Register(c *gin.Context) {
	var in RegisterInput
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.Validation(c, map[string]string{"body": err.Error()})
		return
	}
	if fields := normalizeAndValidateRegisterInput(&in); len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}

	user, err := h.service.Register(c, in)
	if err != nil {
		if errors.Is(err, ErrUsernameTaken) {
			httpx.Fail(c, http.StatusConflict, "username_taken", "nama pengguna sudah digunakan")
			return
		}
		httpx.DatabaseError(c, err)
		return
	}

	h.audit.Write(c, user.StoreID, user.ID, "", "auth.register", "user", user.ID, nil, map[string]any{
		"user":          user,
		"store_name":    in.StoreName,
		"business_type": in.BusinessType,
	}, "", c.GetString("request_id"))
	httpx.Created(c, user)
}

const maxPasswordBytes = 72

func normalizeAndValidateRegisterInput(in *RegisterInput) map[string]string {
	in.StoreName = strings.TrimSpace(in.StoreName)
	in.BusinessType = business.NormalizeType(in.BusinessType)
	in.Username = strings.TrimSpace(in.Username)
	in.FullName = strings.TrimSpace(in.FullName)

	fields := map[string]string{}
	if len(in.StoreName) < 2 {
		fields["store_name"] = "nama toko wajib diisi minimal 2 karakter"
	}
	if len(in.StoreName) > 150 {
		fields["store_name"] = "nama toko maksimal 150 karakter"
	}
	if !business.IsValidType(in.BusinessType) {
		fields["business_type"] = "jenis usaha wajib dipilih dari daftar yang tersedia"
	}
	if len(in.Username) < 3 {
		fields["username"] = "nama pengguna wajib diisi minimal 3 karakter"
	}
	if len(in.Username) > 80 {
		fields["username"] = "nama pengguna maksimal 80 karakter"
	}
	if len(in.FullName) < 2 {
		fields["full_name"] = "nama lengkap wajib diisi minimal 2 karakter"
	}
	if len(in.FullName) > 150 {
		fields["full_name"] = "nama lengkap maksimal 150 karakter"
	}
	if len(in.Password) < 12 {
		fields["password"] = "kata sandi wajib diisi minimal 12 karakter"
	}
	if len(in.Password) > maxPasswordBytes {
		fields["password"] = "kata sandi maksimal 72 byte"
	}
	return fields
}

func (h *Handler) Login(c *gin.Context) {
	var in LoginInput
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.Validation(c, map[string]string{"body": err.Error()})
		return
	}
	applyDeviceDefaults(c, &in)
	result, deviceID, err := h.service.Login(c, in)
	if err != nil {
		h.audit.Write(c, "", "", "", "auth.login_failed", "user", "", nil, map[string]any{"username": in.Username, "success": false}, "", c.GetString("request_id"))
		code := "invalid_credentials"
		status := http.StatusUnauthorized
		if errors.Is(err, ErrInactive) {
			code = "account_inactive"
			status = http.StatusForbidden
		} else if errors.Is(err, ErrLocked) {
			code = "account_locked"
			status = http.StatusLocked
		}
		message := "nama pengguna, kata sandi, atau status akun tidak valid"
		switch {
		case errors.Is(err, ErrDeviceRevoked):
			status, code, message = http.StatusForbidden, "device_revoked", "komputer kasir ini sudah dicabut aksesnya"
		case errors.Is(err, ErrDevicePending):
			status, code, message = http.StatusForbidden, "device_pending", "komputer kasir baru menunggu persetujuan pemilik toko"
		case !errors.Is(err, ErrInvalidCredentials) && !errors.Is(err, ErrInactive) && !errors.Is(err, ErrLocked):
			slog.Error("login_failed", "request_id", c.GetString("request_id"), "error", err)
			status, code, message = http.StatusInternalServerError, "internal_error", "terjadi kesalahan pada server"
		}
		httpx.Fail(c, status, code, message)
		return
	}
	h.audit.Write(c, result.User.StoreID, result.User.ID, deviceID, "auth.login", "user", result.User.ID, nil, map[string]any{"success": true}, "", c.GetString("request_id"))
	httpx.OK(c, result)
}

func applyDeviceDefaults(c *gin.Context, in *LoginInput) {
	in.Username = strings.TrimSpace(in.Username)
	in.DeviceCode = strings.TrimSpace(in.DeviceCode)
	in.DeviceName = strings.TrimSpace(in.DeviceName)
	in.DeviceFingerprint = strings.TrimSpace(in.DeviceFingerprint)

	seed := in.Username + "|" + c.ClientIP() + "|" + c.Request.UserAgent()
	digest := sha256.Sum256([]byte(seed))
	encoded := hex.EncodeToString(digest[:])
	if in.DeviceCode == "" {
		in.DeviceCode = "web-" + encoded[:20]
	}
	if in.DeviceName == "" {
		in.DeviceName = "Komputer Kasir"
	}
	if in.DeviceFingerprint == "" {
		in.DeviceFingerprint = encoded
	}
}

func (h *Handler) Refresh(c *gin.Context) {
	var in struct {
		RefreshToken string `json:"refresh_token" binding:"required"`
	}
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"refresh_token": "wajib diisi"})
		return
	}
	result, err := h.service.Refresh(c, in.RefreshToken)
	if err != nil {
		httpx.Fail(c, http.StatusUnauthorized, "invalid_refresh_token", "refresh token tidak valid")
		return
	}
	httpx.OK(c, result)
}

func (h *Handler) Logout(c *gin.Context) {
	var in struct {
		RefreshToken string `json:"refresh_token" binding:"required"`
	}
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"refresh_token": "wajib diisi"})
		return
	}
	if err := h.repo.RevokeRefresh(c, HashRefreshToken(in.RefreshToken)); err != nil {
		httpx.DatabaseError(c, err)
		return
	}
	httpx.NoContent(c)
}

func (h *Handler) Me(c *gin.Context) {
	user, err := h.repo.FindUserByID(c, c.GetString("user_id"))
	if err != nil {
		httpx.DatabaseError(c, err)
		return
	}
	httpx.OK(c, user)
}

func (h *Handler) OfflineGrant(c *gin.Context) {
	result, err := h.service.OfflineGrant(c, c.GetString("user_id"), c.GetString("device_id"))
	if err != nil {
		httpx.DatabaseError(c, err)
		return
	}
	httpx.OK(c, result)
}
