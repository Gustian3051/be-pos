package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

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

func (h *Handler) Bootstrap(c *gin.Context) {
	var in BootstrapInput
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.Validation(c, map[string]string{"body": err.Error()})
		return
	}
	user, err := h.service.Bootstrap(c, in)
	if err != nil {
		httpx.Fail(c, http.StatusConflict, "bootstrap_unavailable", "akun pemilik sudah dibuat atau toko belum tersedia")
		return
	}
	h.audit.Write(c, user.StoreID, user.ID, "", "auth.bootstrap", "user", user.ID, nil, user, "", c.GetString("request_id"))
	httpx.Created(c, user)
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
		httpx.Fail(c, status, code, "nama pengguna, kata sandi, atau status akun tidak valid")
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
	_ = h.repo.RevokeRefresh(c, HashRefreshToken(in.RefreshToken))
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
