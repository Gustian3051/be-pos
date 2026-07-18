package report

import (
	"encoding/csv"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/pos/backend/internal/platform/httpx"
	"strconv"
	"time"
)

type Handler struct{ repo *Repository }

func NewHandler(r *Repository) *Handler { return &Handler{r} }
func (h *Handler) Summary(c *gin.Context) {
	f, t := period(c)
	v, e := h.repo.SalesSummary(c, c.GetString("store_id"), f, t)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) Products(c *gin.Context) {
	f, t := period(c)
	limit := 20
	if v, e := strconv.Atoi(c.Query("limit")); e == nil && v > 0 && v <= 100 {
		limit = v
	}
	v, e := h.repo.ProductSales(c, c.GetString("store_id"), f, t, limit, c.Query("order") == "slow")
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) InventoryOverview(c *gin.Context) {
	limit := 6
	if value, err := strconv.Atoi(c.Query("limit")); err == nil && value > 0 && value <= 20 {
		limit = value
	}
	result, err := h.repo.InventoryOverview(c, c.GetString("store_id"), limit)
	if err != nil {
		httpx.DatabaseError(c, err)
		return
	}
	httpx.OK(c, result)
}

func (h *Handler) Inventory(c *gin.Context) {
	v, e := h.repo.Inventory(c, c.GetString("store_id"))
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	if c.Query("format") == "csv" {
		c.Header("Content-Type", "text/csv; charset=utf-8")
		c.Header("Content-Disposition", `attachment; filename="inventory.csv"`)
		w := csv.NewWriter(c.Writer)
		_ = w.Write([]string{"SKU", "Nama", "Satuan", "Stok", "Stok Minimum", "Nilai Stok"})
		for _, x := range v {
			_ = w.Write([]string{fmt.Sprint(x["sku"]), fmt.Sprint(x["name"]), fmt.Sprint(x["unit"]), quantityCSV(x["quantity_milli"]), quantityCSV(x["minimum_stock_milli"]), fmt.Sprint(x["stock_value"])})
		}
		w.Flush()
		return
	}
	httpx.OK(c, v)
}

func (h *Handler) InventoryMovements(c *gin.Context) {
	f, t := period(c)
	limit := 100
	if c.Query("format") == "csv" {
		limit = 100000
	} else if v, e := strconv.Atoi(c.Query("limit")); e == nil && v > 0 && v <= 500 {
		limit = v
	}
	v, e := h.repo.InventoryMovements(c, c.GetString("store_id"), f, t, limit)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	if c.Query("format") == "csv" {
		c.Header("Content-Type", "text/csv; charset=utf-8")
		c.Header("Content-Disposition", `attachment; filename="inventory-movements.csv"`)
		w := csv.NewWriter(c.Writer)
		_ = w.Write([]string{"Tanggal", "Jenis", "SKU", "Nama", "Satuan Dicatat", "Jumlah Dicatat", "Satuan Terkecil", "Perubahan Stok", "Saldo Setelah", "Estimasi Nilai", "Catatan"})
		for _, x := range v["details"].([]map[string]any) {
			_ = w.Write([]string{fmt.Sprint(x["occurred_at"]), fmt.Sprint(x["movement_type"]), fmt.Sprint(x["sku"]), fmt.Sprint(x["name"]), fmt.Sprint(x["display_unit"]), quantityCSV(x["display_quantity_milli"]), fmt.Sprint(x["unit"]), quantityCSV(x["quantity_milli"]), quantityCSV(x["balance_after_milli"]), fmt.Sprint(x["estimated_value"]), fmt.Sprint(x["reason"])})
		}
		w.Flush()
		return
	}
	httpx.OK(c, v)
}

func (h *Handler) Prices(c *gin.Context) {
	tier := c.Query("tier")
	v, e := h.repo.ProductPrices(c, c.GetString("store_id"), tier)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	if c.Query("format") == "csv" {
		c.Header("Content-Type", "text/csv; charset=utf-8")
		c.Header("Content-Disposition", `attachment; filename="prices.csv"`)
		w := csv.NewWriter(c.Writer)
		if tier == "all" {
			_ = w.Write([]string{"SKU", "Barcode Satuan", "Nama", "Satuan", "Harga Umum", "Harga Reseller", "Harga Agen"})
			for _, x := range v {
				_ = w.Write([]string{fmt.Sprint(x["sku"]), fmt.Sprint(x["barcode"]), fmt.Sprint(x["name"]), fmt.Sprint(x["unit"]), fmt.Sprint(x["sale_price_general"]), fmt.Sprint(x["sale_price_reseller"]), fmt.Sprint(x["sale_price_agent"])})
			}
		} else {
			_ = w.Write([]string{"SKU", "Barcode Satuan", "Nama", "Satuan", "Harga"})
			for _, x := range v {
				_ = w.Write([]string{fmt.Sprint(x["sku"]), fmt.Sprint(x["barcode"]), fmt.Sprint(x["name"]), fmt.Sprint(x["unit"]), fmt.Sprint(x["sale_price"])})
			}
		}
		w.Flush()
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) Receivables(c *gin.Context) {
	v, e := h.repo.Receivables(c, c.GetString("store_id"))
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) Payables(c *gin.Context) {
	v, e := h.repo.Payables(c, c.GetString("store_id"))
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) Export(c *gin.Context) {
	c.Header("Content-Type", "text/csv; charset=utf-8")
	kind := c.Param("type")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-report.csv"`, kind))
	w := csv.NewWriter(c.Writer)
	defer w.Flush()
	storeID := c.GetString("store_id")
	from, to := period(c)
	switch kind {
	case "sales":
		v, e := h.repo.SalesSummary(c, storeID, from, to)
		if e != nil {
			httpx.DatabaseError(c, e)
			return
		}
		_ = w.Write([]string{"Dari", "Sampai", "Jumlah Transaksi", "Penjualan Bersih", "Harga Pokok Penjualan", "Pemakaian Pribadi", "Laba Kotor"})
		_ = w.Write([]string{from.Format(time.RFC3339), to.Format(time.RFC3339), fmt.Sprint(v["transaction_count"]), fmt.Sprint(v["net_sales"]), fmt.Sprint(v["cogs"]), fmt.Sprint(v["personal_use_cost"]), fmt.Sprint(v["gross_profit"])})
	case "products":
		v, e := h.repo.ProductSales(c, storeID, from, to, 100000, false)
		if e != nil {
			httpx.DatabaseError(c, e)
			return
		}
		_ = w.Write([]string{"SKU", "Nama", "Jumlah Terjual", "Total Penjualan"})
		for _, x := range v {
			_ = w.Write([]string{fmt.Sprint(x["sku"]), fmt.Sprint(x["name"]), quantityCSV(x["quantity_milli"]), fmt.Sprint(x["sales_total"])})
		}
	case "inventory":
		v, e := h.repo.Inventory(c, storeID)
		if e != nil {
			httpx.DatabaseError(c, e)
			return
		}
		_ = w.Write([]string{"SKU", "Nama", "Satuan", "Stok", "Stok Minimum", "Nilai Stok"})
		for _, x := range v {
			_ = w.Write([]string{fmt.Sprint(x["sku"]), fmt.Sprint(x["name"]), fmt.Sprint(x["unit"]), quantityCSV(x["quantity_milli"]), quantityCSV(x["minimum_stock_milli"]), fmt.Sprint(x["stock_value"])})
		}
	case "inventory-movements":
		v, e := h.repo.InventoryMovements(c, storeID, from, to, 100000)
		if e != nil {
			httpx.DatabaseError(c, e)
			return
		}
		_ = w.Write([]string{"Tanggal", "Jenis", "SKU", "Nama", "Satuan Dicatat", "Jumlah Dicatat", "Satuan Terkecil", "Perubahan Stok", "Saldo Setelah", "Estimasi Nilai", "Catatan"})
		for _, x := range v["details"].([]map[string]any) {
			_ = w.Write([]string{fmt.Sprint(x["occurred_at"]), fmt.Sprint(x["movement_type"]), fmt.Sprint(x["sku"]), fmt.Sprint(x["name"]), fmt.Sprint(x["display_unit"]), quantityCSV(x["display_quantity_milli"]), fmt.Sprint(x["unit"]), quantityCSV(x["quantity_milli"]), quantityCSV(x["balance_after_milli"]), fmt.Sprint(x["estimated_value"]), fmt.Sprint(x["reason"])})
		}
	case "receivables":
		v, e := h.repo.Receivables(c, storeID)
		if e != nil {
			httpx.DatabaseError(c, e)
			return
		}
		_ = w.Write([]string{"Saldo Terbuka", "Saldo Jatuh Tempo"})
		_ = w.Write([]string{fmt.Sprint(v["open_balance"]), fmt.Sprint(v["overdue_balance"])})
	case "payables":
		v, e := h.repo.Payables(c, storeID)
		if e != nil {
			httpx.DatabaseError(c, e)
			return
		}
		_ = w.Write([]string{"Saldo Terbuka", "Saldo Jatuh Tempo"})
		_ = w.Write([]string{fmt.Sprint(v["open_balance"]), fmt.Sprint(v["overdue_balance"])})
	default:
		httpx.Fail(c, 400, "invalid_report_type", "jenis laporan tidak didukung")
	}
}
func quantityCSV(value any) string {
	raw, err := strconv.ParseInt(fmt.Sprint(value), 10, 64)
	if err != nil {
		return fmt.Sprint(value)
	}
	whole := raw / 1000
	fraction := raw % 1000
	if fraction == 0 {
		return strconv.FormatInt(whole, 10)
	}
	if fraction < 0 {
		fraction = -fraction
	}
	valueText := fmt.Sprintf("%d.%03d", whole, fraction)
	for len(valueText) > 0 && valueText[len(valueText)-1] == '0' {
		valueText = valueText[:len(valueText)-1]
	}
	return valueText
}

func period(c *gin.Context) (time.Time, time.Time) {
	now := time.Now().UTC()
	f := now.AddDate(0, 0, -30)
	t := now.AddDate(0, 0, 1)
	if v, e := time.Parse(time.RFC3339, c.Query("from")); e == nil {
		f = v
	}
	if v, e := time.Parse(time.RFC3339, c.Query("to")); e == nil {
		t = v
	}
	return f, t
}
