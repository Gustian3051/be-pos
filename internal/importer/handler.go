package importer

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

const (
	xlsxType  = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	maxIssues = 200
)

type handler struct{ d httpx.Deps }

// Register memasang route impor di bawah rg yang sudah terautentikasi.
func Register(rg *gin.RouterGroup, d httpx.Deps) {
	h := &handler{d}
	write := auth.Require("catalog.write")
	rg.GET("/products/import/template", write, h.template)
	// Harga ikut ditulis; tanpa izin harga, harga akan hilang diam-diam.
	price := auth.Require("pricing.write")
	rg.POST("/products/import/check", write, price, h.check)
	rg.POST("/products/import", write, price, h.save)
}

type Report struct {
	Products      int       `json:"products"`
	Units         int       `json:"units"`
	NewUnits      []NewUnit `json:"new_units"`
	NewCategories []string  `json:"new_categories"`
	NewBrands     []string  `json:"new_brands"`
	StockRows     int       `json:"stock_rows"`
	StockValueRp  num.Money `json:"stock_value_rp"`
	ErrorCount    int       `json:"error_count"`
	Errors        []Issue   `json:"errors"`
	Warnings      []Issue   `json:"warnings"`
}

func report(p Plan) Report {
	limit := func(issues []Issue) []Issue {
		if len(issues) > maxIssues {
			return issues[:maxIssues]
		}
		return append([]Issue{}, issues...)
	}
	out := Report{Products: len(p.Products), NewUnits: append([]NewUnit{}, p.NewUnits...),
		NewCategories: append([]string{}, p.NewCategories...), NewBrands: append([]string{}, p.NewBrands...),
		StockRows: p.StockRows, StockValueRp: p.StockValue, ErrorCount: len(p.Errors), Errors: limit(p.Errors), Warnings: limit(p.Warnings)}
	for _, product := range p.Products {
		out.Units += len(product.Units)
	}
	return out
}

// @Summary  Template Excel impor produk
// @Tags     catalog
// @Produce  application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
// @Success  200 {file} file
// @Router   /api/v1/products/import/template [get]
func (h *handler) template(c *gin.Context) {
	data, err := Template()
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	c.Header("Content-Disposition", `attachment; filename="template-produk.xlsx"`)
	c.Data(http.StatusOK, xlsxType, data)
}

// upload membaca berkas dan memeriksa izin yang tidak bergantung isinya.
func (h *handler) upload(c *gin.Context) (rows []Row, name string, err error) {
	header, err := c.FormFile("file")
	if err != nil {
		return nil, "", httpx.Invalid("file", "unggah berkas .xlsx, maksimal 1 MB")
	}
	file, err := header.Open()
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, "", err
	}
	if rows, err = Read(data); err != nil {
		return nil, "", httpx.Invalid("file", err.Error())
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, filepath.Base(header.Filename))
	if runes := []rune(name); len(runes) > 120 {
		name = string(runes[:120])
	}
	return rows, name, nil
}

// build membaca data toko lalu menyusun rencana.
func build(c *gin.Context, q db.Querier, rows []Row) (Plan, Existing, error) {
	have, err := existing(c.Request.Context(), q)
	if err != nil {
		return Plan{}, have, err
	}
	plan := Build(rows, have)
	if plan.StockRows > 0 && !auth.From(c).Has("inventory.opening") {
		return plan, have, httpx.Forbidden()
	}
	return plan, have, nil
}

// @Summary  Periksa berkas impor tanpa menyimpan apa pun
// @Tags     catalog
// @Accept   multipart/form-data
// @Produce  json
// @Param    file formData file true "Berkas .xlsx, maks 1 MB"
// @Success  200  {object} object{data=Report}
// @Failure  422  {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/products/import/check [post]
func (h *handler) check(c *gin.Context) {
	rows, _, err := h.upload(c)
	var plan Plan
	if err == nil {
		err = db.InTx(c.Request.Context(), h.d.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly},
			func(tx pgx.Tx) (err error) {
				plan, _, err = build(c, tx, rows)
				return err
			})
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusOK, report(plan))
}

// @Summary     Impor produk dan stok awal
// @Description Semua atau tidak sama sekali. SKU yang sudah ada ditolak, jadi pengiriman ulang tidak menggandakan.
// @Tags        catalog
// @Accept      multipart/form-data
// @Produce     json
// @Param       file formData file true "Berkas .xlsx, maks 1 MB"
// @Success     201  {object} object{data=Report}
// @Failure     409  {object} httpx.ErrorEnvelope
// @Failure     422  {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/products/import [post]
func (h *handler) save(c *gin.Context) {
	rows, name, err := h.upload(c)
	var out Report
	if err == nil {
		ctx := c.Request.Context()
		err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
			plan, err := Import(ctx, tx, h.d, auth.From(c), rows, name)
			out = report(plan)
			return err
		})
	}
	// Data bisa berubah lewat layar lain di tengah penyimpanan.
	if db.IsUnique(err, "products_sku_key", "product_barcodes_barcode_key", "units_symbol_key", "categories_name_key", "brands_name_key") {
		err = httpx.Conflict("IMPORT_CHANGED", "Data toko berubah saat menyimpan. Periksa berkas lagi.")
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.Data(c, http.StatusCreated, out)
}
