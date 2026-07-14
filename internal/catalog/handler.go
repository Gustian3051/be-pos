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
func (h *Handler) Products(c *gin.Context) {
	limit, offset := httpx.Page(c)
	v, e := h.repo.ListProducts(c, c.GetString("store_id"), c.Query("q"), c.Query("status"), limit, offset)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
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
	if e != nil {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_recipe", "resep hanya dapat memakai bahan aktif dari toko yang sama")
		return
	}
	h.log(c, "product.recipe.update", v.ProductID, nil, v)
	httpx.OK(c, v)
}
func (h *Handler) CreateProduct(c *gin.Context) {
	var in ProductInput
	if c.ShouldBindJSON(&in) != nil {
		httpx.Validation(c, map[string]string{"body": "input produk tidak valid"})
		return
	}
	v, e := h.service.CreateProduct(c, c.GetString("store_id"), in)
	if e != nil {
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_product", "produk tidak valid atau duplikat")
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
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	h.log(c, "product_unit.create", v.ID, nil, v)
	httpx.Created(c, v)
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
