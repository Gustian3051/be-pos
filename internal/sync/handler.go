package sync

import (
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/httpx"
	"net/http"
	"strconv"
	"time"
)

type Handler struct{ repo *Repository }

func NewHandler(r *Repository) *Handler { return &Handler{r} }
func (h *Handler) Push(c *gin.Context) {
	var in PushInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "batch sinkronisasi tidak valid"})
		return
	}
	results := make([]OperationResult, 0, len(in.Operations))
	hasFailure := false
	permissions, _ := c.Get("permissions")
	permissionList, _ := permissions.([]string)
	for _, op := range in.Operations {
		required := map[string]string{"sale.create": "sale.create", "inventory.adjust": "inventory.manage"}[op.Type]
		if required == "" || !auth.HasPermission(permissionList, required) {
			hasFailure = true
			results = append(results, OperationResult{ID: op.ID, DeviceSequence: op.DeviceSequence, Status: "failed", ErrorCode: "forbidden", Message: "anda tidak memiliki izin untuk tindakan ini"})
			continue
		}
		v := h.repo.Process(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), c.GetString("role"), c.GetString("request_id"), op)
		if v.Status != "succeeded" {
			hasFailure = true
		}
		results = append(results, v)
	}
	status := http.StatusOK
	if hasFailure {
		status = http.StatusMultiStatus
	}
	c.JSON(status, httpx.Envelope{Data: gin.H{"operations": results}})
}
func (h *Handler) Pull(c *gin.Context) {
	cursor := c.Query("cursor")
	if cursor == "" {
		cursor = time.Unix(0, 0).UTC().Format(time.RFC3339Nano)
	}
	limit := 200
	if value, err := strconv.Atoi(c.Query("limit")); err == nil && value > 0 {
		limit = value
	}
	if limit > 500 {
		limit = 500
	}
	pullPermissions, _ := c.Get("permissions")
	permissionList, _ := pullPermissions.([]string)
	data, err := h.repo.Pull(c, c.GetString("store_id"), cursor, limit, permissionList)
	if err != nil {
		if errors.Is(err, ErrInvalidCursor) {
			httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_cursor", "penanda pembaruan data tidak valid; mulai ulang proses pembaruan")
			return
		}
		httpx.DatabaseError(c, err)
		return
	}
	httpx.OK(c, data)
}
func (h *Handler) Devices(c *gin.Context) {
	v, e := h.repo.DeviceHealth(c, c.GetString("store_id"))
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
