// Package catalog mengurus kategori, merek, unit, produk, harga dan barcode.
package catalog

import (
	"context"
	"slices"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/master"
)

var (
	regulatoryClasses = []string{"GENERAL", "TOBACCO", "CIGAR", "E_CIGARETTE"}
	dimensions        = []string{"COUNT", "MASS", "VOLUME"}
)

func oneOf(field, value string, allowed []string) error {
	if !slices.Contains(allowed, value) {
		return httpx.Invalid(field, "nilai tidak dikenal")
	}
	return nil
}

// ---------------------------------------------------------------- Kategori

type Category struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	RegulatoryClass string    `json:"regulatory_class"`
	IsActive        bool      `json:"is_active"`
	Version         int64     `json:"version,string"`
}

func (r Category) Key() uuid.UUID    { return r.ID }
func (r Category) RowVersion() int64 { return r.Version }

var categories = master.Table[Category]{
	Entity: "category",
	Query:  `SELECT t.id,t.name,t.regulatory_class,t.is_active,t.version FROM categories t`,
	Scan: func(row pgx.Row) (v Category, err error) {
		err = row.Scan(&v.ID, &v.Name, &v.RegulatoryClass, &v.IsActive, &v.Version)
		return v, err
	},
	Duplicates: map[string]*httpx.Error{"categories_name_key": httpx.Conflict("DUPLICATE_NAME", "Nama kategori sudah dipakai.")},
}

type CategoryRequest struct {
	Name            *string `json:"name"`
	RegulatoryClass *string `json:"regulatory_class"`
	IsActive        *bool   `json:"is_active"`
}

// merge menerapkan field yang dikirim lalu memvalidasi hasilnya.
func (in CategoryRequest) merge(v Category) (Category, error) {
	if in.Name != nil {
		v.Name = *in.Name
	}
	if in.RegulatoryClass != nil {
		v.RegulatoryClass = *in.RegulatoryClass
	}
	if in.IsActive != nil {
		v.IsActive = *in.IsActive
	}
	name, err := httpx.Text("name", v.Name, 80)
	if err != nil {
		return v, err
	}
	v.Name = name
	return v, oneOf("regulatory_class", v.RegulatoryClass, regulatoryClasses)
}

// @Summary  Daftar kategori
// @Tags     catalog
// @Produce  json
// @Param    cursor query    string false "Cursor"
// @Param    limit  query    int    false "1-100"
// @Success  200    {object} object{data=[]Category,meta=httpx.Meta}
// @Router   /api/v1/categories [get]
func (h *handler) listCategories(c *gin.Context) {
	db.ListByName(c, h.d.Pool, categories.Query, &db.Filter{}, categories.Scan,
		func(v Category) (string, uuid.UUID) { return v.Name, v.ID })
}

// @Summary  Tambah kategori
// @Tags     catalog
// @Accept   json
// @Produce  json
// @Param    body body     CategoryRequest true "Kategori"
// @Success  201  {object} object{data=Category}
// @Failure  409  {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/categories [post]
func (h *handler) createCategory(c *gin.Context) {
	var in CategoryRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	v, err := in.merge(Category{ID: uuid.New(), IsActive: true})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	categories.Create(c, h.d, v.ID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO categories(id,name,regulatory_class,is_active) VALUES($1,$2,$3,$4)`,
			v.ID, v.Name, v.RegulatoryClass, v.IsActive)
		return err
	})
}

// @Summary     Ubah kategori
// @Description Mengubah klasifikasi butuh compliance.write.
// @Tags        catalog
// @Accept      json
// @Produce     json
// @Param       id       path     string          true "ID"
// @Param       If-Match header   string          true "Versi"
// @Param       body     body     CategoryRequest true "Perubahan"
// @Success     200      {object} object{data=Category}
// @Failure     403      {object} httpx.ErrorEnvelope
// @Failure     412      {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/categories/{id} [patch]
func (h *handler) patchCategory(c *gin.Context) {
	var in CategoryRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	actor := auth.From(c)
	categories.Patch(c, h.d, h.classificationLock(in.RegulatoryClass != nil), func(ctx context.Context, tx pgx.Tx, before Category) error {
		v, err := in.merge(before)
		if err != nil {
			return err
		}
		changed := v.RegulatoryClass != before.RegulatoryClass
		if changed && !actor.Has("compliance.write") {
			return httpx.Forbidden()
		}
		if _, err := tx.Exec(ctx, `UPDATE categories SET name=$2,regulatory_class=$3,is_active=$4,version=version+1 WHERE id=$1`,
			v.ID, v.Name, v.RegulatoryClass, v.IsActive); err != nil {
			return err
		}
		if changed {
			return applyClassToProducts(ctx, tx, v.ID, v.RegulatoryClass)
		}
		return nil
	})
}

// ---------------------------------------------------------------- Merek

type Brand struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	IsActive bool      `json:"is_active"`
	Version  int64     `json:"version,string"`
}

func (r Brand) Key() uuid.UUID    { return r.ID }
func (r Brand) RowVersion() int64 { return r.Version }

var brands = master.Table[Brand]{
	Entity: "brand",
	Query:  `SELECT t.id,t.name,t.is_active,t.version FROM brands t`,
	Scan: func(row pgx.Row) (v Brand, err error) {
		err = row.Scan(&v.ID, &v.Name, &v.IsActive, &v.Version)
		return v, err
	},
	Duplicates: map[string]*httpx.Error{"brands_name_key": httpx.Conflict("DUPLICATE_NAME", "Nama merek sudah dipakai.")},
}

type BrandRequest struct {
	Name     *string `json:"name"`
	IsActive *bool   `json:"is_active"`
}

func (in BrandRequest) merge(v Brand) (Brand, error) {
	if in.Name != nil {
		v.Name = *in.Name
	}
	if in.IsActive != nil {
		v.IsActive = *in.IsActive
	}
	name, err := httpx.Text("name", v.Name, 80)
	v.Name = name
	return v, err
}

// @Summary  Daftar merek
// @Tags     catalog
// @Produce  json
// @Param    cursor query    string false "Cursor"
// @Param    limit  query    int    false "1-100"
// @Success  200    {object} object{data=[]Brand,meta=httpx.Meta}
// @Router   /api/v1/brands [get]
func (h *handler) listBrands(c *gin.Context) {
	db.ListByName(c, h.d.Pool, brands.Query, &db.Filter{}, brands.Scan,
		func(v Brand) (string, uuid.UUID) { return v.Name, v.ID })
}

// @Summary  Tambah merek
// @Tags     catalog
// @Accept   json
// @Produce  json
// @Param    body body     BrandRequest true "Merek"
// @Success  201  {object} object{data=Brand}
// @Failure  409  {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/brands [post]
func (h *handler) createBrand(c *gin.Context) {
	var in BrandRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	v, err := in.merge(Brand{ID: uuid.New(), IsActive: true})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	brands.Create(c, h.d, v.ID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO brands(id,name,is_active) VALUES($1,$2,$3)`, v.ID, v.Name, v.IsActive)
		return err
	})
}

// @Summary  Ubah merek
// @Tags     catalog
// @Accept   json
// @Produce  json
// @Param    id       path     string       true "ID"
// @Param    If-Match header   string       true "Versi"
// @Param    body     body     BrandRequest true "Perubahan"
// @Success  200      {object} object{data=Brand}
// @Failure  412      {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/brands/{id} [patch]
func (h *handler) patchBrand(c *gin.Context) {
	var in BrandRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	brands.Patch(c, h.d, nil, func(ctx context.Context, tx pgx.Tx, before Brand) error {
		v, err := in.merge(before)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE brands SET name=$2,is_active=$3,version=version+1 WHERE id=$1`, v.ID, v.Name, v.IsActive)
		return err
	})
}

// ---------------------------------------------------------------- Unit

type MeasureUnit struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Symbol    string    `json:"symbol"`
	Dimension string    `json:"dimension"`
	IsActive  bool      `json:"is_active"`
	Version   int64     `json:"version,string"`
}

func (r MeasureUnit) Key() uuid.UUID    { return r.ID }
func (r MeasureUnit) RowVersion() int64 { return r.Version }

var measureUnits = master.Table[MeasureUnit]{
	Entity: "unit",
	Query:  `SELECT t.id,t.name,t.symbol,t.dimension,t.is_active,t.version FROM units t`,
	Scan: func(row pgx.Row) (v MeasureUnit, err error) {
		err = row.Scan(&v.ID, &v.Name, &v.Symbol, &v.Dimension, &v.IsActive, &v.Version)
		return v, err
	},
	Duplicates: map[string]*httpx.Error{"units_symbol_key": httpx.Conflict("DUPLICATE_SYMBOL", "Simbol unit sudah dipakai.")},
}

type UnitRequest struct {
	Name      *string `json:"name"`
	Symbol    *string `json:"symbol"`
	Dimension *string `json:"dimension"`
	IsActive  *bool   `json:"is_active"`
}

func (in UnitRequest) merge(v MeasureUnit) (MeasureUnit, error) {
	if in.Name != nil {
		v.Name = *in.Name
	}
	if in.Symbol != nil {
		v.Symbol = *in.Symbol
	}
	if in.Dimension != nil {
		v.Dimension = *in.Dimension
	}
	if in.IsActive != nil {
		v.IsActive = *in.IsActive
	}
	var err error
	if v.Name, err = httpx.Text("name", v.Name, 40); err != nil {
		return v, err
	}
	if v.Symbol, err = httpx.Text("symbol", v.Symbol, 16); err != nil {
		return v, err
	}
	return v, oneOf("dimension", v.Dimension, dimensions)
}

// @Summary  Daftar unit
// @Tags     catalog
// @Produce  json
// @Param    cursor query    string false "Cursor"
// @Param    limit  query    int    false "1-100"
// @Success  200    {object} object{data=[]MeasureUnit,meta=httpx.Meta}
// @Router   /api/v1/units [get]
func (h *handler) listUnits(c *gin.Context) {
	db.ListByName(c, h.d.Pool, measureUnits.Query, &db.Filter{}, measureUnits.Scan,
		func(v MeasureUnit) (string, uuid.UUID) { return v.Name, v.ID })
}

// @Summary  Tambah unit
// @Tags     catalog
// @Accept   json
// @Produce  json
// @Param    body body     UnitRequest true "Unit"
// @Success  201  {object} object{data=MeasureUnit}
// @Failure  409  {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/units [post]
func (h *handler) createUnit(c *gin.Context) {
	var in UnitRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	v, err := in.merge(MeasureUnit{ID: uuid.New(), IsActive: true})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	measureUnits.Create(c, h.d, v.ID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO units(id,name,symbol,dimension,is_active) VALUES($1,$2,$3,$4,$5)`,
			v.ID, v.Name, v.Symbol, v.Dimension, v.IsActive)
		return err
	})
}

// @Summary     Ubah unit
// @Description Dimensi tidak bisa diubah bila unit sudah dipakai produk.
// @Tags        catalog
// @Accept      json
// @Produce     json
// @Param       id       path     string      true "ID"
// @Param       If-Match header   string      true "Versi"
// @Param       body     body     UnitRequest true "Perubahan"
// @Success     200      {object} object{data=MeasureUnit}
// @Failure     409      {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/units/{id} [patch]
func (h *handler) patchUnit(c *gin.Context) {
	var in UnitRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	measureUnits.Patch(c, h.d, nil, func(ctx context.Context, tx pgx.Tx, before MeasureUnit) error {
		v, err := in.merge(before)
		if err != nil {
			return err
		}
		if v.Dimension != before.Dimension {
			used, err := unitInUse(ctx, tx, v.ID)
			if err != nil {
				return err
			}
			if used {
				return httpx.Conflict("UNIT_IMMUTABLE", "Dimensi unit yang sudah dipakai tidak bisa diubah.")
			}
		}
		_, err = tx.Exec(ctx, `UPDATE units SET name=$2,symbol=$3,dimension=$4,is_active=$5,version=version+1 WHERE id=$1`,
			v.ID, v.Name, v.Symbol, v.Dimension, v.IsActive)
		return err
	})
}
