package catalog

import (
	"encoding/json"
	"errors"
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
		httpx.DatabaseError(c, e)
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
		httpx.DatabaseError(c, e)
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
	v, e := h.repo.UpdateCategory(c, c.GetString("store_id"), c.Param("id"), in.Name, in.Status, in.Version)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "category.update", v.ID, nil, v)
	httpx.OK(c, v)
}
func (h *Handler) DeleteCategory(c *gin.Context) {
	if e := h.repo.DeleteCategory(c, c.GetString("store_id"), c.Param("id")); e != nil {
		if errors.Is(e, ErrCategoryInUse) {
			httpx.Fail(c, http.StatusConflict, "category_in_use", "kategori masih dipakai produk; nonaktifkan kategori sebagai gantinya")
			return
		}
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "category.delete", c.Param("id"), nil, nil)
	httpx.NoContent(c)
}
func (h *Handler) Units(c *gin.Context) {
	v, e := h.repo.ListUnits(c, c.GetString("store_id"))
	if e != nil {
		httpx.DatabaseError(c, e)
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
		httpx.DatabaseError(c, e)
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
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "input tidak valid"})
		return
	}
	v, e := h.repo.UpdateUnit(c, c.GetString("store_id"), c.Param("id"), in.Code, in.Name, in.AllowsFraction)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "unit.update", v.ID, nil, v)
	httpx.OK(c, v)
}
func (h *Handler) DeleteUnit(c *gin.Context) {
	if e := h.repo.DeleteUnit(c, c.GetString("store_id"), c.Param("id")); e != nil {
		if errors.Is(e, ErrUnitInUse) {
			httpx.Fail(c, http.StatusConflict, "unit_in_use", "satuan masih dipakai produk dan tidak dapat dihapus")
			return
		}
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "unit.delete", c.Param("id"), nil, nil)
	httpx.NoContent(c)
}
func (h *Handler) Products(c *gin.Context) {
	page := httpx.Pagination(c)
	v, e := h.repo.ListProducts(c, c.GetString("store_id"), c.Query("q"), c.Query("status"), page.Limit+1, page.Offset)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OKPage(c, v, page)
}
func (h *Handler) Product(c *gin.Context) {
	v, e := h.repo.GetProduct(c, c.GetString("store_id"), c.Param("id"))
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	units, _ := h.repo.ListProductUnits(c, c.GetString("store_id"), v.ID)
	recipe, recipeErr := h.repo.GetRecipe(c, c.GetString("store_id"), v.ID)
	var recipeValue any
	if recipeErr == nil {
		recipeValue = recipe
	}
	httpx.OK(c, gin.H{"product": v, "units": units, "recipe": recipeValue})
}
func (h *Handler) Recipe(c *gin.Context) {
	v, e := h.repo.GetRecipe(c, c.GetString("store_id"), c.Param("id"))
	if e != nil {
		httpx.DatabaseError(c, e)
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
		httpx.DatabaseError(c, e)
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
		httpx.DatabaseError(c, e)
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
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "input produk tidak valid"})
		return
	}
	before, _ := h.repo.GetProduct(c, c.GetString("store_id"), c.Param("id"))
	if in.ProductKind == "" {
		in.ProductKind = before.ProductKind
	}
	if in.Metadata == nil {
		_ = json.Unmarshal(before.Metadata, &in.Metadata)
	}
	v, e := h.repo.UpdateProduct(c, c.GetString("store_id"), c.Param("id"), in.ProductInput, in.Status, in.Version)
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
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "product.update", v.ID, before, v)
	httpx.OK(c, v)
}
func (h *Handler) DeleteProduct(c *gin.Context) {
	before, e := h.repo.GetProduct(c, c.GetString("store_id"), c.Param("id"))
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	if e = h.repo.DeleteProduct(c, c.GetString("store_id"), c.Param("id")); e != nil {
		if errors.Is(e, ErrProductInUse) {
			httpx.Fail(c, http.StatusConflict, "product_in_use", "produk sudah memiliki riwayat transaksi atau stok dan tidak dapat dihapus; nonaktifkan produk sebagai gantinya")
			return
		}
		httpx.DatabaseError(c, e)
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
	if errors.Is(e, ErrProductExists) {
		httpx.Fail(c, http.StatusConflict, "product_unit_barcode_exists", "barcode satuan sudah digunakan; gunakan barcode berbeda")
		return
	}
	if e != nil {
		httpx.DatabaseError(c, e)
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
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "input satuan produk tidak valid"})
		return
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
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "product_unit.update", v.ID, nil, v)
	httpx.OK(c, v)
}

func (h *Handler) DeleteProductUnit(c *gin.Context) {
	if e := h.repo.DeleteProductUnit(c, c.GetString("store_id"), c.Param("unit_id")); e != nil {
		if errors.Is(e, ErrProductInUse) {
			httpx.Fail(c, http.StatusConflict, "product_unit_in_use", "satuan produk sudah memiliki riwayat dan tidak dapat dihapus")
			return
		}
		httpx.DatabaseError(c, e)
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
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "price_rule.create", v.ID, nil, v)
	httpx.Created(c, v)
}
func (h *Handler) PriceRules(c *gin.Context) {
	v, e := h.repo.ListPriceRules(c, c.GetString("store_id"), c.Param("unit_id"))
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) log(c *gin.Context, action, id string, before, after any) {
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), action, "catalog", id, before, after, "", c.GetString("request_id"))
}
