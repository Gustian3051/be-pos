package catalog

import (
	"time"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/pos/backend/internal/platform/audit"
	"github.com/pos/backend/internal/platform/httpx"
)

type Handler struct {
	repo    *Repository
	service *Service
	audit   *audit.Logger
}

func NewHandler(repo *Repository, service *Service, auditLog *audit.Logger) *Handler {
	return &Handler{repo: repo, service: service, audit: auditLog}
}
func (h *Handler) Categories(c *gin.Context) {
	v, e := h.repo.ListCategories(c, c.GetString("store_id"))
	if e != nil {
		databaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) CreateCategory(c *gin.Context) {
	var in struct {
		Name string `json:"name" binding:"required,max=120"`
	}
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"name": "wajib diisi"})
		return
	}
	v, e := h.repo.CreateCategory(c, c.GetString("store_id"), in.Name)
	if e != nil {
		databaseError(c, e)
		return
	}
	h.log(c, "category.create", v.ID, nil, v)
	httpx.Created(c, v)
}
func (h *Handler) UpdateCategory(c *gin.Context) {
	var in struct {
		Name    string `json:"name" binding:"required,max=120"`
		Status  string `json:"status" binding:"required,oneof=active inactive"`
		Version int64  `json:"version" binding:"required,gt=0"`
	}
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "input tidak valid"})
		return
	}
	before, _ := h.repo.snapshot(c, "categories", c.GetString("store_id"), c.Param("id"))
	v, e := h.repo.UpdateCategory(c, c.GetString("store_id"), c.Param("id"), in.Name, in.Status, in.Version)
	if e != nil {
		databaseError(c, e)
		return
	}
	h.log(c, "category.update", v.ID, before, v)
	httpx.OK(c, v)
}
func (h *Handler) DeleteCategory(c *gin.Context) {
	if e := h.repo.DeleteCategory(c, c.GetString("store_id"), c.Param("id")); e != nil {
		if errors.Is(e, ErrCategoryInUse) {
			httpx.Fail(c, http.StatusConflict, "category_in_use", "kategori masih dipakai produk; nonaktifkan kategori sebagai gantinya")
			return
		}
		databaseError(c, e)
		return
	}
	h.log(c, "category.delete", c.Param("id"), nil, nil)
	httpx.NoContent(c)
}
func (h *Handler) Units(c *gin.Context) {
	v, e := h.repo.ListUnits(c, c.GetString("store_id"))
	if e != nil {
		databaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) CreateUnit(c *gin.Context) {
	var in struct {
		Code           string `json:"code" binding:"required,max=24"`
		Name           string `json:"name" binding:"required,max=80"`
		AllowsFraction bool   `json:"allows_fraction"`
	}
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "input tidak valid"})
		return
	}
	v, e := h.repo.CreateUnit(c, c.GetString("store_id"), in.Code, in.Name, in.AllowsFraction)
	if e != nil {
		databaseError(c, e)
		return
	}
	h.log(c, "unit.create", v.ID, nil, v)
	httpx.Created(c, v)
}
func (h *Handler) UpdateUnit(c *gin.Context) {
	var in struct {
		Code           string `json:"code" binding:"required,max=24"`
		Name           string `json:"name" binding:"required,max=80"`
		AllowsFraction bool   `json:"allows_fraction"`
	}
	fraction, e := h.repo.UnitAllowsFraction(c, c.GetString("store_id"), c.Param("id"))
	if e != nil {
		databaseError(c, e)
		return
	}
	in.AllowsFraction = fraction
	if _, err := httpx.BindMerged(c, &in); err != nil {
		httpx.Validation(c, map[string]string{"body": "input tidak valid"})
		return
	}
	before, _ := h.repo.snapshot(c, "units", c.GetString("store_id"), c.Param("id"))
	v, e := h.repo.UpdateUnit(c, c.GetString("store_id"), c.Param("id"), in.Code, in.Name, in.AllowsFraction)
	if e != nil {
		databaseError(c, e)
		return
	}
	h.log(c, "unit.update", v.ID, before, v)
	httpx.OK(c, v)
}
func (h *Handler) DeleteUnit(c *gin.Context) {
	if e := h.repo.DeleteUnit(c, c.GetString("store_id"), c.Param("id")); e != nil {
		if errors.Is(e, ErrUnitInUse) {
			httpx.Fail(c, http.StatusConflict, "unit_in_use", "satuan masih dipakai produk dan tidak dapat dihapus")
			return
		}
		databaseError(c, e)
		return
	}
	h.log(c, "unit.delete", c.Param("id"), nil, nil)
	httpx.NoContent(c)
}
func (h *Handler) Products(c *gin.Context) {
	page := httpx.Pagination(c)
	v, e := h.repo.ListProducts(c, c.GetString("store_id"), c.Query("q"), c.Query("status"), page.Limit+1, page.Offset)
	if e != nil {
		databaseError(c, e)
		return
	}
	httpx.OKPage(c, v, page)
}
func (h *Handler) Product(c *gin.Context) {
	v, e := h.repo.GetProduct(c, c.GetString("store_id"), c.Param("id"))
	if e != nil {
		databaseError(c, e)
		return
	}
	units, unitErr := h.repo.ListProductUnits(c, c.GetString("store_id"), v.ID)
	if unitErr != nil {
		databaseError(c, unitErr)
		return
	}
	recipe, recipeErr := h.repo.GetRecipe(c, c.GetString("store_id"), v.ID)
	var recipeValue any
	if recipeErr == nil {
		recipeValue = recipe
	} else if !errors.Is(recipeErr, pgx.ErrNoRows) {
		databaseError(c, recipeErr)
		return
	}
	httpx.OK(c, gin.H{"product": v, "units": units, "recipe": recipeValue})
}
func (h *Handler) Recipe(c *gin.Context) {
	v, e := h.repo.GetRecipe(c, c.GetString("store_id"), c.Param("id"))
	if e != nil {
		databaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) SaveRecipe(c *gin.Context) {
	var in RecipeInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "komposisi resep tidak valid"})
		return
	}
	v, e := h.repo.SaveRecipe(c, c.GetString("store_id"), c.Param("id"), in)
	if errors.Is(e, ErrInvalidRecipe) {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_recipe", "resep hanya dapat memakai bahan aktif dari toko yang sama")
		return
	}
	if e != nil {
		databaseError(c, e)
		return
	}
	h.log(c, "product.recipe.update", v.ProductID, nil, v)
	httpx.OK(c, v)
}
func (h *Handler) CreateProduct(c *gin.Context) {
	var in CreateProductInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "format produk, harga, atau resep tidak valid"})
		return
	}
	v, e := h.service.CreateProduct(c, c.GetString("store_id"), in)
	if errors.Is(e, ErrProductExists) {
		httpx.Fail(c, http.StatusConflict, "product_exists", "SKU atau barcode sudah digunakan; ubah data atau buka produk yang sudah ada")
		return
	}
	if errors.Is(e, ErrInvalidReference) {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_product_reference", "satuan, kategori, atau pemasok tidak valid untuk toko ini")
		return
	}
	if errors.Is(e, ErrRecipeRequired) {
		httpx.Fail(c, http.StatusUnprocessableEntity, "recipe_required", "produk racikan wajib memiliki minimal satu bahan")
		return
	}
	if errors.Is(e, ErrInvalidRecipe) {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_recipe", "resep harus berisi bahan aktif yang unik dari toko yang sama")
		return
	}
	if errors.Is(e, ErrInvalidProduct) {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_product", "SKU, nama, jenis produk, stok, atau harga tidak valid")
		return
	}
	if e != nil {
		databaseError(c, e)
		return
	}
	h.log(c, "product.create", v.ID, nil, v)
	httpx.Created(c, v)
}
func (h *Handler) UpdateProduct(c *gin.Context) {
	var in struct {
		ProductInput
		Status  string `json:"status" binding:"required,oneof=active inactive"`
		Version int64  `json:"version" binding:"required,gt=0"`
	}
	before, loadErr := h.repo.GetProduct(c, c.GetString("store_id"), c.Param("id"))
	if loadErr != nil {
		databaseError(c, loadErr)
		return
	}
	// Salinan: decode menulis lewat pointer yang sama bila dipakai bersama.
	in.ProductInput = ProductInput{
		CategoryID: clone(before.CategoryID), PrimarySupplierID: clone(before.PrimarySupplierID), BaseUnitID: before.BaseUnitID,
		SKU: before.SKU, Barcode: clone(before.Barcode), Name: before.Name, Brand: before.Brand, ProductKind: before.ProductKind,
		MinimumStockMilli: before.MinimumStockMilli, TrackBatch: before.TrackBatch,
	}
	in.Status = before.Status
	if _, err := httpx.BindMerged(c, &in); err != nil {
		httpx.Validation(c, map[string]string{"body": "input produk tidak valid"})
		return
	}
	if in.ProductKind == "" {
		in.ProductKind = before.ProductKind
	}
	if in.Metadata == nil {
		_ = json.Unmarshal(before.Metadata, &in.Metadata)
	}
	// SKU lama dipertahankan apa adanya selama tidak diubah.
	candidate := in.ProductInput
	keepSKU := candidate.SKU == before.SKU
	if keepSKU {
		candidate.SKU = "TETAP"
	}
	normalized, validationErr := normalizeProductInput(candidate)
	if keepSKU {
		normalized.SKU = before.SKU
	}
	if validationErr != nil {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_product", "SKU, nama, jenis produk, atau stok minimum tidak valid")
		return
	}
	in.ProductInput = normalized
	if in.ProductKind == "menu" && before.ProductKind != "menu" {
		if _, recipeErr := h.repo.GetRecipe(c, c.GetString("store_id"), c.Param("id")); recipeErr != nil {
			httpx.Fail(c, http.StatusUnprocessableEntity, "recipe_required", "simpan resep sebelum mengubah produk menjadi menu")
			return
		}
	}
	v, e := h.repo.UpdateProduct(c, c.GetString("store_id"), c.Param("id"), in.ProductInput, in.Status, in.Version)
	if errors.Is(e, ErrBaseUnitInUse) {
		httpx.Fail(c, http.StatusConflict, "base_unit_in_use", "satuan dasar tidak dapat diganti selama produk memiliki satuan lain")
		return
	}
	if errors.Is(e, ErrProtectedProductField) {
		httpx.Fail(c, http.StatusConflict, "product_history_locked", "satuan dasar, jenis produk, dan pelacakan batch tidak boleh diubah setelah produk memiliki riwayat transaksi atau stok")
		return
	}
	if errors.Is(e, ErrProductExists) {
		httpx.Fail(c, http.StatusConflict, "product_exists", "SKU atau barcode sudah digunakan produk/satuan lain")
		return
	}
	if errors.Is(e, ErrInvalidReference) {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_reference", "kategori, pemasok, atau satuan bukan milik toko ini")
		return
	}
	if e != nil {
		databaseError(c, e)
		return
	}
	h.log(c, "product.update", v.ID, before, v)
	httpx.OK(c, v)
}
func (h *Handler) DeleteProduct(c *gin.Context) {
	before, e := h.repo.GetProduct(c, c.GetString("store_id"), c.Param("id"))
	if e != nil {
		databaseError(c, e)
		return
	}
	if e = h.repo.DeleteProduct(c, c.GetString("store_id"), c.Param("id")); e != nil {
		if errors.Is(e, ErrProductInUse) {
			httpx.Fail(c, http.StatusConflict, "product_in_use", "produk sudah memiliki riwayat transaksi atau stok dan tidak dapat dihapus; nonaktifkan produk sebagai gantinya")
			return
		}
		databaseError(c, e)
		return
	}
	h.log(c, "product.delete", before.ID, before, nil)
	httpx.NoContent(c)
}
func (h *Handler) AddUnit(c *gin.Context) {
	var in ProductUnitInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "input satuan tidak valid"})
		return
	}
	v, e := h.repo.AddProductUnit(c, c.GetString("store_id"), c.Param("id"), in)
	if errors.Is(e, ErrProductUnitExists) {
		httpx.Fail(c, http.StatusConflict, "product_unit_exists", "satuan ini sudah ada pada produk")
		return
	}
	if errors.Is(e, ErrInvalidProduct) {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_product", "isi satuan dasar harus 1")
		return
	}
	if errors.Is(e, ErrProductExists) {
		httpx.Fail(c, http.StatusConflict, "product_unit_barcode_exists", "barcode satuan sudah digunakan; gunakan barcode berbeda")
		return
	}
	if e != nil {
		databaseError(c, e)
		return
	}
	h.log(c, "product_unit.create", v.ID, nil, v)
	httpx.Created(c, v)
}
func (h *Handler) UpdateProductUnit(c *gin.Context) {
	var in struct {
		ProductUnitInput
		Version int64 `json:"version" binding:"required,gt=0"`
	}
	current, loadErr := h.repo.ProductUnit(c, c.GetString("store_id"), c.Param("unit_id"))
	if loadErr != nil {
		databaseError(c, loadErr)
		return
	}
	in.ProductUnitInput = ProductUnitInput{
		UnitID: current.UnitID, Barcode: current.Barcode, ConversionFactorMilli: current.ConversionFactorMilli,
		SalePrice: current.SalePrice, SalePriceGeneral: current.SalePriceGeneral, SalePriceReseller: current.SalePriceReseller,
		SalePriceAgent: current.SalePriceAgent, PurchasePrice: current.PurchasePrice, IsDefaultSale: current.IsDefaultSale,
	}
	sent, bindErr := httpx.BindMerged(c, &in)
	if bindErr != nil {
		httpx.Validation(c, map[string]string{"body": "input satuan produk tidak valid"})
		return
	}
	// sale_price adalah nama lama harga umum: keduanya mengikuti yang dikirim.
	if sent["sale_price"] && !sent["sale_price_general"] {
		in.SalePriceGeneral = in.SalePrice
	}
	if sent["sale_price_general"] && !sent["sale_price"] {
		in.SalePrice = in.SalePriceGeneral
	}
	v, e := h.repo.UpdateProductUnit(
		c,
		c.GetString("store_id"),
		c.GetString("user_id"),
		c.GetString("device_id"),
		c.Param("unit_id"),
		in.ProductUnitInput,
		in.Version,
	)
	if errors.Is(e, ErrProtectedProductField) {
		httpx.Fail(c, http.StatusConflict, "product_unit_history_locked", "satuan dasar tidak dapat diubah, atau jenis satuan ini sudah digunakan pada riwayat stok/transaksi")
		return
	}
	if errors.Is(e, ErrProductUnitCommercialHistory) {
		httpx.Fail(c, http.StatusConflict, "product_unit_conversion_locked", "isi satuan tidak dapat diubah karena satuan ini sudah digunakan pada penjualan atau pembelian; tambahkan satuan baru agar riwayat transaksi tetap akurat")
		return
	}
	if errors.Is(e, ErrProductUnitStockCorrection) {
		httpx.Fail(c, http.StatusConflict, "product_unit_stock_correction_failed", "isi satuan belum dapat diubah otomatis karena koreksi stok dapat menyebabkan data batch atau saldo stok tidak valid; koreksi stok menggunakan satuan dasar terlebih dahulu")
		return
	}
	if errors.Is(e, ErrProductExists) {
		httpx.Fail(c, http.StatusConflict, "product_unit_barcode_exists", "barcode sudah digunakan produk/satuan lain")
		return
	}
	if errors.Is(e, ErrInvalidReference) {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_reference", "satuan bukan milik toko ini")
		return
	}
	if e != nil {
		databaseError(c, e)
		return
	}
	h.log(c, "product_unit.update", v.ID, current, v)
	httpx.OK(c, v)
}

func (h *Handler) DeleteProductUnit(c *gin.Context) {
	if e := h.repo.DeleteProductUnit(c, c.GetString("store_id"), c.Param("unit_id")); e != nil {
		if errors.Is(e, ErrBaseUnitInUse) {
			httpx.Fail(c, http.StatusConflict, "base_unit_required", "satuan dasar produk tidak dapat dihapus")
			return
		}
		if errors.Is(e, ErrProductInUse) {
			httpx.Fail(c, http.StatusConflict, "product_unit_in_use", "satuan produk sudah memiliki riwayat dan tidak dapat dihapus")
			return
		}
		databaseError(c, e)
		return
	}
	h.log(c, "product_unit.delete", c.Param("unit_id"), nil, nil)
	httpx.NoContent(c)
}

func (h *Handler) AddPriceRule(c *gin.Context) {
	var in PriceRuleInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "aturan harga tidak valid"})
		return
	}
	v, e := h.repo.AddPriceRule(c, c.GetString("store_id"), c.Param("unit_id"), in)
	if e != nil {
		databaseError(c, e)
		return
	}
	h.log(c, "price_rule.create", v.ID, nil, v)
	httpx.Created(c, v)
}
func (h *Handler) PriceRules(c *gin.Context) {
	v, e := h.repo.ListPriceRules(c, c.GetString("store_id"), c.Param("unit_id"))
	if e != nil {
		databaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) log(c *gin.Context, action, id string, before, after any) {
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), action, "catalog", id, before, after, "", c.GetString("request_id"))
}

// databaseError memetakan duplikat ke 409.
func databaseError(c *gin.Context, err error) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		httpx.Fail(c, http.StatusConflict, "already_exists", "nama atau kode sudah digunakan")
		return
	}
	httpx.DatabaseError(c, err)
}

func clone(value *string) *string {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

// UpdatePriceRule mengubah aturan harga; field yang tidak dikirim dipertahankan.
func (h *Handler) UpdatePriceRule(c *gin.Context) {
	before, e := h.repo.PriceRule(c, c.GetString("store_id"), c.Param("id"))
	if e != nil {
		databaseError(c, e)
		return
	}
	until := before.EffectiveUntil
	if until != nil {
		copied := *until
		until = &copied
	}
	in := PriceRuleInput{MinimumQuantityMilli: before.MinimumQuantityMilli, Price: before.Price, EffectiveFrom: before.EffectiveFrom, EffectiveUntil: until}
	if _, err := httpx.BindMerged(c, &in); err != nil {
		httpx.Validation(c, map[string]string{"body": "aturan harga tidak valid"})
		return
	}
	if before.EffectiveUntil != nil && !before.EffectiveUntil.After(time.Now()) {
		httpx.Fail(c, http.StatusConflict, "price_rule_ended", "aturan harga sudah berakhir; buat aturan baru")
		return
	}
	id, e := h.repo.UpdatePriceRule(c, before.ID, in)
	if e != nil {
		databaseError(c, e)
		return
	}
	h.log(c, "price_rule.update", id, before, in)
	httpx.OK(c, gin.H{"id": id})
}

func (h *Handler) DeletePriceRule(c *gin.Context) {
	before, e := h.repo.PriceRule(c, c.GetString("store_id"), c.Param("id"))
	if e != nil {
		databaseError(c, e)
		return
	}
	if e = h.repo.DeletePriceRule(c, before.ID); e != nil {
		databaseError(c, e)
		return
	}
	h.log(c, "price_rule.delete", before.ID, before, nil)
	httpx.NoContent(c)
}
