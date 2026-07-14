package sync

import (
	"github.com/gin-gonic/gin"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/httpx"
	"net/http"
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
		v := h.repo.Process(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), c.GetString("role"), op)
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
	since := time.Unix(0, 0).UTC()
	if v, e := time.Parse(time.RFC3339Nano, c.Query("cursor")); e == nil {
		since = v
	}
	data, e := h.repo.Pull(c, c.GetString("store_id"), since)
	if e != nil {
		httpx.DatabaseError(c, e)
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
