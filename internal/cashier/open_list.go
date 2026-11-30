package cashier

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/platform/httpx"
)

// OpenShift sengaja tanpa angka kas: hanya untuk memilih laci.
type OpenShift struct {
	ID           uuid.UUID `json:"id"`
	RegisterCode string    `json:"register_code"`
	CashierName  string    `json:"cashier_name"`
	OpenedAt     time.Time `json:"opened_at"`
}

// @Summary  Shift yang sedang terbuka, untuk memilih laci
// @Tags     cashier
// @Produce  json
// @Success  200 {object} object{data=[]OpenShift}
// @Router   /api/v1/cashier/sessions/open [get]
func (h *handler) openList(c *gin.Context) {
	rows, err := h.d.Pool.Query(c.Request.Context(), `SELECT s.id,r.code,u.display_name,s.opened_at
		FROM cashier_sessions s JOIN registers r ON r.id=s.register_id JOIN users u ON u.id=s.user_id
		WHERE s.status='OPEN' ORDER BY r.code`)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[OpenShift])
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if list == nil {
		list = []OpenShift{}
	}
	httpx.Data(c, http.StatusOK, list)
}
