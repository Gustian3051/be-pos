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
		_ = w.Write([]string{"SKU", "Nama", "Satuan", "Stok Milli", "Stok Minimum", "Nilai Stok"})
		for _, x := range v {
			_ = w.Write([]string{fmt.Sprint(x["sku"]), fmt.Sprint(x["name"]), fmt.Sprint(x["unit"]), fmt.Sprint(x["quantity_milli"]), fmt.Sprint(x["minimum_stock_milli"]), fmt.Sprint(x["stock_value"])})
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
		_ = w.Write([]string{"Dari", "Sampai", "Jumlah Transaksi", "Penjualan Bersih", "Estimasi HPP", "Estimasi Laba Kotor"})
		_ = w.Write([]string{from.Format(time.RFC3339), to.Format(time.RFC3339), fmt.Sprint(v["transaction_count"]), fmt.Sprint(v["net_sales"]), fmt.Sprint(v["estimated_cogs"]), fmt.Sprint(v["estimated_gross_profit"])})
	case "products":
		v, e := h.repo.ProductSales(c, storeID, from, to, 100, false)
		if e != nil {
			httpx.DatabaseError(c, e)
			return
		}
		_ = w.Write([]string{"SKU", "Nama", "Kuantitas Milli", "Total Penjualan"})
		for _, x := range v {
			_ = w.Write([]string{fmt.Sprint(x["sku"]), fmt.Sprint(x["name"]), fmt.Sprint(x["quantity_milli"]), fmt.Sprint(x["sales_total"])})
		}
	case "inventory":
		v, e := h.repo.Inventory(c, storeID)
		if e != nil {
			httpx.DatabaseError(c, e)
			return
		}
		_ = w.Write([]string{"SKU", "Nama", "Satuan", "Stok Milli", "Stok Minimum", "Nilai Stok"})
		for _, x := range v {
			_ = w.Write([]string{fmt.Sprint(x["sku"]), fmt.Sprint(x["name"]), fmt.Sprint(x["unit"]), fmt.Sprint(x["quantity_milli"]), fmt.Sprint(x["minimum_stock_milli"]), fmt.Sprint(x["stock_value"])})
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
