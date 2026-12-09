package production

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/idempotency"
)

type handler struct{ d httpx.Deps }

// Register memasang route produksi batch di bawah rg yang sudah terautentikasi.
func Register(rg *gin.RouterGroup, d httpx.Deps) {
	h := &handler{d}
	rg.GET("/production-orders", auth.Require("production.read"), h.listProductions)
	rg.POST("/production-orders", auth.Require("production.post"), h.createProduction)
	rg.GET("/production-orders/:id", auth.Require("production.read"), h.getProduction)
}

// @Summary     Produksi batch baru
// @Description Kurangi stok bahan, tambah stok produk jadi.
// @Tags        production
// @Accept      json
// @Produce     json
// @Param       Idempotency-Key header   string                 true "Key"
// @Param       body            body     ProductionOrderRequest true "Produksi"
// @Success     201             {object} object{data=ProductionOrder}
// @Failure     409             {object} httpx.ErrorEnvelope
// @Failure     422             {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/production-orders [post]
func (h *handler) createProduction(c *gin.Context) {
	var in ProductionOrderRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	actor := auth.From(c)
	request, err := idempotency.FromHTTP(c, actor.UserID, "production.post", in)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	status, body, err := idempotency.Run(ctx, h.d.Pool, request, func(tx pgx.Tx) (idempotency.Result, error) {
		out, err := h.postProduction(ctx, tx, actor, in)
		if err != nil {
			return idempotency.Result{}, err
		}
		return idempotency.Result{Status: http.StatusCreated, Body: out, ResourceID: &out.ID}, nil
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	idempotency.Write(c, status, body)
}

// @Summary  Daftar produksi, terbaru dulu
// @Tags     production
// @Produce  json
// @Param    cursor query    string false "Cursor"
// @Param    limit  query    int    false "1-100"
// @Success  200    {object} object{data=[]ProductionOrderSummary,meta=httpx.Meta}
// @Router   /api/v1/production-orders [get]
func (h *handler) listProductions(c *gin.Context) {
	parts, limit, err := httpx.Page(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	filter := &db.Filter{}
	if parts != nil {
		var at time.Time
		var id uuid.UUID
		var parseErr error
		if len(parts) == 2 {
			at, parseErr = time.Parse(time.RFC3339Nano, parts[0])
			if parseErr == nil {
				id, parseErr = uuid.Parse(parts[1])
			}
		}
		if len(parts) != 2 || parseErr != nil {
			httpx.Fail(c, httpx.BadCursor())
			return
		}
		n := len(filter.Args)
		filter.Args = append(filter.Args, at, id)
		filter.Raw(fmt.Sprintf("(t.produced_at, t.id) < ($%d, $%d)", n+1, n+2))
	}
	args := append(filter.Args, limit+1)
	rows, err := h.d.Pool.Query(c.Request.Context(),
		fmt.Sprintf("%s%s ORDER BY t.produced_at DESC, t.id DESC LIMIT $%d", summaryQuery, filter.Where(), len(args)), args...)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ProductionOrderSummary, error) {
		return scanSummary(r)
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if items == nil {
		items = []ProductionOrderSummary{}
	}
	var next *string
	if len(items) > limit {
		items = items[:limit]
		cursor := httpx.EncodeCursor(c, items[limit-1].ProducedAt.Format(time.RFC3339Nano), items[limit-1].ID.String())
		next = &cursor
	}
	httpx.List(c, items, next, limit)
}

// @Summary  Detail produksi
// @Tags     production
// @Produce  json
// @Param    id  path     string true "ID"
// @Success  200 {object} object{data=ProductionOrder}
// @Failure  404 {object} httpx.ErrorEnvelope
// @Router   /api/v1/production-orders/{id} [get]
func (h *handler) getProduction(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	out, err := loadOrder(c.Request.Context(), h.d.Pool, id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusOK, out)
}
