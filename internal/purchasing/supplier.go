// Package purchasing mengurus supplier dan pembelian lunas.
package purchasing

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/master"
)

type handler struct{ d httpx.Deps }

// Register memasang route pembelian di bawah rg yang sudah terautentikasi.
func Register(rg *gin.RouterGroup, d httpx.Deps) {
	h := &handler{d}
	rg.GET("/suppliers", auth.Require("suppliers.read"), h.listSuppliers)
	rg.POST("/suppliers", auth.Require("suppliers.write"), h.createSupplier)
	rg.PATCH("/suppliers/:id", auth.Require("suppliers.write"), h.patchSupplier)
	rg.GET("/purchases", auth.Require("purchasing.read"), h.listPurchases)
	rg.POST("/purchases", auth.Require("purchasing.post"), h.createPurchase)
	rg.GET("/purchases/:id", auth.Require("purchasing.read"), h.getPurchase)
	correct := auth.Require("purchasing.correct")
	rg.POST("/purchases/:id/returns/preview", correct, h.previewReturn)
	rg.POST("/purchases/:id/returns", correct, h.postReturn)
	rg.POST("/purchases/:id/corrections/preview", correct, h.previewCorrection)
	rg.POST("/purchases/:id/corrections", correct, h.postCorrection)
}

type Supplier struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Phone    string    `json:"phone"`
	Address  string    `json:"address"`
	IsActive bool      `json:"is_active"`
	Version  int64     `json:"version,string"`
}

func (s Supplier) Key() uuid.UUID    { return s.ID }
func (s Supplier) RowVersion() int64 { return s.Version }

var suppliers = master.Table[Supplier]{
	Entity: "supplier",
	Query:  `SELECT t.id,t.name,t.phone,t.address,t.is_active,t.version FROM suppliers t`,
	Scan: func(row pgx.Row) (s Supplier, err error) {
		err = row.Scan(&s.ID, &s.Name, &s.Phone, &s.Address, &s.IsActive, &s.Version)
		return s, err
	},
}

type SupplierRequest struct {
	Name     *string `json:"name"`
	Phone    *string `json:"phone"`
	Address  *string `json:"address"`
	IsActive *bool   `json:"is_active"`
}

func (in SupplierRequest) merge(s Supplier) (Supplier, error) {
	if in.Name != nil {
		s.Name = *in.Name
	}
	if in.Phone != nil {
		s.Phone = *in.Phone
	}
	if in.Address != nil {
		s.Address = *in.Address
	}
	if in.IsActive != nil {
		s.IsActive = *in.IsActive
	}
	var err error
	if s.Name, err = httpx.Text("name", s.Name, 120); err != nil {
		return s, err
	}
	if s.Phone, err = httpx.OptionalText("phone", s.Phone, 40); err != nil {
		return s, err
	}
	s.Address, err = httpx.OptionalText("address", s.Address, 300)
	return s, err
}

// @Summary  Daftar supplier
// @Tags     suppliers
// @Produce  json
// @Param    cursor query    string false "Cursor"
// @Param    limit  query    int    false "1-100"
// @Success  200    {object} object{data=[]Supplier,meta=httpx.Meta}
// @Router   /api/v1/suppliers [get]
func (h *handler) listSuppliers(c *gin.Context) {
	db.ListByName(c, h.d.Pool, suppliers.Query, &db.Filter{}, suppliers.Scan,
		func(s Supplier) (string, uuid.UUID) { return s.Name, s.ID })
}

// @Summary  Tambah supplier
// @Tags     suppliers
// @Accept   json
// @Produce  json
// @Param    body body     SupplierRequest true "Supplier"
// @Success  201  {object} object{data=Supplier}
// @Security CSRFToken
// @Router   /api/v1/suppliers [post]
func (h *handler) createSupplier(c *gin.Context) {
	var in SupplierRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	s, err := in.merge(Supplier{ID: uuid.New(), IsActive: true})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	suppliers.Create(c, h.d, s.ID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO suppliers(id,name,phone,address,is_active) VALUES($1,$2,$3,$4,$5)`,
			s.ID, s.Name, s.Phone, s.Address, s.IsActive)
		return err
	})
}

// @Summary  Ubah supplier
// @Tags     suppliers
// @Accept   json
// @Produce  json
// @Param    id       path     string          true "ID"
// @Param    If-Match header   string          true "Versi"
// @Param    body     body     SupplierRequest true "Perubahan"
// @Success  200      {object} object{data=Supplier}
// @Failure  412      {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/suppliers/{id} [patch]
func (h *handler) patchSupplier(c *gin.Context) {
	var in SupplierRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	suppliers.Patch(c, h.d, nil, func(ctx context.Context, tx pgx.Tx, before Supplier) error {
		s, err := in.merge(before)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE suppliers SET name=$2,phone=$3,address=$4,is_active=$5,version=version+1 WHERE id=$1`,
			s.ID, s.Name, s.Phone, s.Address, s.IsActive)
		return err
	})
}
