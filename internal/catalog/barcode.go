package catalog

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
)

type AddBarcodeRequest struct {
	Barcode string `json:"barcode"`
}

// @Summary  Tambah barcode ke satu unit
// @Tags     catalog
// @Accept   json
// @Produce  json
// @Param    id     path     string            true "ID produk"
// @Param    unitId path     string            true "ID product_unit"
// @Param    body   body     AddBarcodeRequest true "Barcode"
// @Success  201    {object} object{data=Barcode}
// @Failure  409    {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/products/{id}/units/{unitId}/barcodes [post]
func (h *handler) addBarcode(c *gin.Context) {
	productID, unitID, err := productUnitPath(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in AddBarcodeRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	code, err := normalizeBarcode(in.Barcode)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := auth.From(c)
	out := Barcode{ID: uuid.New(), Barcode: code, IsActive: true}
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := requireUnit(ctx, tx, productID, unitID); err != nil {
			return err
		}
		if err := insertBarcode(ctx, tx, out.ID, unitID, code); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "barcode.create", EntityType: "barcode", EntityID: &out.ID, After: out})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusCreated, out)
}

type PatchBarcodeRequest struct {
	IsActive *bool `json:"is_active"`
}

// @Summary  Aktifkan atau nonaktifkan barcode
// @Tags     catalog
// @Accept   json
// @Produce  json
// @Param    id   path     string              true "ID barcode"
// @Param    body body     PatchBarcodeRequest true "Status"
// @Success  200  {object} object{data=Barcode}
// @Failure  404  {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/barcodes/{id} [patch]
func (h *handler) patchBarcode(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in PatchBarcodeRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	if in.IsActive == nil {
		httpx.Fail(c, httpx.Invalid("is_active", "wajib diisi"))
		return
	}
	ctx := c.Request.Context()
	actor := auth.From(c)
	var out Barcode
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE product_barcodes SET is_active=$2 WHERE id=$1 RETURNING id,barcode,is_active`, id, *in.IsActive).
			Scan(&out.ID, &out.Barcode, &out.IsActive)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound()
		}
		if err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "barcode.update", EntityType: "barcode", EntityID: &id, After: out})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusOK, out)
}
