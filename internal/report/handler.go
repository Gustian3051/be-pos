package report

import (
	"encoding/csv"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/httpx"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Handler struct{ repo *Repository }

func NewHandler(r *Repository) *Handler { return &Handler{r} }
func (h *Handler) Summary(c *gin.Context) {
	f, t, ok := h.period(c)
	if !ok {
		return
	}
	v, e := h.repo.SalesSummary(c, c.GetString("store_id"), f, t)
	if e != nil {
		httpx.DatabaseError(c, e)
		return
	}
	httpx.OK(c, v)
}
func (h *Handler) Products(c *gin.Context) {
	f, t, ok := h.period(c)
	if !ok {
		return
	}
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
			_ = w.Write([]string{textCSV(x["sku"]), textCSV(x["name"]), textCSV(x["unit"]), quantityCSV(x["quantity_milli"]), quantityCSV(x["minimum_stock_milli"]), fmt.Sprint(x["stock_value"])})
		}
		w.Flush()
		return
	}
	httpx.OK(c, v)
}

func (h *Handler) InventoryMovements(c *gin.Context) {
	f, t, ok := h.period(c)
	if !ok {
		return
	}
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
			_ = w.Write([]string{fmt.Sprint(x["occurred_at"]), fmt.Sprint(x["movement_type"]), textCSV(x["sku"]), textCSV(x["name"]), textCSV(x["display_unit"]), quantityCSV(x["display_quantity_milli"]), textCSV(x["unit"]), quantityCSV(x["quantity_milli"]), quantityCSV(x["balance_after_milli"]), fmt.Sprint(x["estimated_value"]), textCSV(x["reason"])})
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
				_ = w.Write([]string{textCSV(x["sku"]), textCSV(x["barcode"]), textCSV(x["name"]), textCSV(x["unit"]), fmt.Sprint(x["sale_price_general"]), fmt.Sprint(x["sale_price_reseller"]), fmt.Sprint(x["sale_price_agent"])})
			}
		} else {
			_ = w.Write([]string{"SKU", "Barcode Satuan", "Nama", "Satuan", "Harga"})
			for _, x := range v {
				_ = w.Write([]string{textCSV(x["sku"]), textCSV(x["barcode"]), textCSV(x["name"]), textCSV(x["unit"]), fmt.Sprint(x["sale_price"])})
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

const exportLimit = 100000

func (h *Handler) Export(c *gin.Context) {
	if kind := c.Param("type"); kind == "receivables" || kind == "payables" {
		permissions, _ := c.Get("permissions")
		list, _ := permissions.([]string)
		if !auth.HasPermission(list, "report.financial") {
			httpx.Fail(c, http.StatusForbidden, "forbidden", "anda tidak memiliki izin untuk tindakan ini")
			return
		}
	}
	from, to, ok := h.period(c)
	if !ok {
		return
	}
	kind := c.Param("type")
	// Ekspor besar boleh lebih lama dari batas tulis server.
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Now().Add(5 * time.Minute))
	csvHeaders := func() {
		c.Header("Content-Type", "text/csv; charset=utf-8")
		c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-report.csv"`, kind))
	}
	w := csv.NewWriter(c.Writer)
	defer w.Flush()
	storeID := c.GetString("store_id")
	switch kind {
	case "sales":
		v, e := h.repo.SalesSummary(c, storeID, from, to)
		if e != nil {
			httpx.DatabaseError(c, e)
			return
		}
		csvHeaders()
		_ = w.Write([]string{"Dari", "Sampai", "Jumlah Transaksi", "Penjualan Bersih", "Harga Pokok Penjualan", "Pemakaian Pribadi", "Laba Kotor"})
		_ = w.Write([]string{from.Format(time.RFC3339), to.Format(time.RFC3339), fmt.Sprint(v["transaction_count"]), fmt.Sprint(v["net_sales"]), fmt.Sprint(v["cogs"]), fmt.Sprint(v["personal_use_cost"]), fmt.Sprint(v["gross_profit"])})
	case "products":
		v, e := h.repo.ProductSales(c, storeID, from, to, exportLimit, false)
		if e != nil {
			httpx.DatabaseError(c, e)
			return
		}
		csvHeaders()
		_ = w.Write([]string{"SKU", "Nama", "Jumlah Terjual", "Total Penjualan"})
		for _, x := range v {
			_ = w.Write([]string{textCSV(x["sku"]), textCSV(x["name"]), quantityCSV(x["quantity_milli"]), fmt.Sprint(x["sales_total"])})
		}
	case "inventory":
		v, e := h.repo.Inventory(c, storeID)
		if e != nil {
			httpx.DatabaseError(c, e)
			return
		}
		csvHeaders()
		_ = w.Write([]string{"SKU", "Nama", "Satuan", "Stok", "Stok Minimum", "Nilai Stok"})
		for _, x := range v {
			_ = w.Write([]string{textCSV(x["sku"]), textCSV(x["name"]), textCSV(x["unit"]), quantityCSV(x["quantity_milli"]), quantityCSV(x["minimum_stock_milli"]), fmt.Sprint(x["stock_value"])})
		}
	case "inventory-movements":
		v, e := h.repo.InventoryMovements(c, storeID, from, to, exportLimit)
		if e != nil {
			httpx.DatabaseError(c, e)
			return
		}
		csvHeaders()
		_ = w.Write([]string{"Tanggal", "Jenis", "SKU", "Nama", "Satuan Dicatat", "Jumlah Dicatat", "Satuan Terkecil", "Perubahan Stok", "Saldo Setelah", "Estimasi Nilai", "Catatan"})
		details := v["details"].([]map[string]any)
		if len(details) == exportLimit {
			defer func() { _ = w.Write([]string{"TERPOTONG: persempit periode"}) }()
		}
		for _, x := range details {
			_ = w.Write([]string{fmt.Sprint(x["occurred_at"]), fmt.Sprint(x["movement_type"]), textCSV(x["sku"]), textCSV(x["name"]), textCSV(x["display_unit"]), quantityCSV(x["display_quantity_milli"]), textCSV(x["unit"]), quantityCSV(x["quantity_milli"]), quantityCSV(x["balance_after_milli"]), fmt.Sprint(x["estimated_value"]), textCSV(x["reason"])})
		}
	case "receivables":
		v, e := h.repo.Receivables(c, storeID)
		if e != nil {
			httpx.DatabaseError(c, e)
			return
		}
		csvHeaders()
		_ = w.Write([]string{"Saldo Terbuka", "Saldo Jatuh Tempo"})
		_ = w.Write([]string{fmt.Sprint(v["open_balance"]), fmt.Sprint(v["overdue_balance"])})
	case "payables":
		v, e := h.repo.Payables(c, storeID)
		if e != nil {
			httpx.DatabaseError(c, e)
			return
		}
		csvHeaders()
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
	sign := ""
	if raw < 0 {
		sign, raw = "-", -raw
	}
	whole := raw / 1000
	fraction := raw % 1000
	if fraction == 0 {
		return sign + strconv.FormatInt(whole, 10)
	}
	valueText := fmt.Sprintf("%d.%03d", whole, fraction)
	for len(valueText) > 0 && valueText[len(valueText)-1] == '0' {
		valueText = valueText[:len(valueText)-1]
	}
	return sign + valueText
}

// textCSV menetralkan teks yang akan dibaca spreadsheet sebagai formula.
func textCSV(value any) string {
	var text string
	switch v := value.(type) {
	case nil:
		return ""
	case *string:
		if v == nil {
			return ""
		}
		text = *v
	default:
		text = fmt.Sprint(v)
	}
	if text != "" && strings.ContainsRune("=+-@\t\r", rune(text[0])) {
		return "'" + text
	}
	return text
}

// period membaca from/to (RFC3339 atau YYYY-MM-DD menurut zona toko; to
// bertanggal mencakup hari itu). Input salah dijawab 422.
func (h *Handler) period(c *gin.Context) (time.Time, time.Time, bool) {
	now := time.Now().UTC()
	from, to := now.AddDate(0, 0, -30), now.AddDate(0, 0, 1)
	location, err := h.repo.Location(c, c.GetString("store_id"))
	if err != nil {
		httpx.DatabaseError(c, err)
		return from, to, false
	}
	read := func(name string, value *time.Time, days int) bool {
		raw := c.Query(name)
		if raw == "" {
			return true
		}
		if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
			*value = parsed
			return true
		}
		if parsed, err := time.ParseInLocation("2006-01-02", raw, location); err == nil {
			*value = parsed.AddDate(0, 0, days)
			return true
		}
		httpx.Validation(c, map[string]string{name: "gunakan format YYYY-MM-DD atau RFC3339"})
		return false
	}
	if !read("from", &from, 0) || !read("to", &to, 1) {
		return from, to, false
	}
	if !from.Before(to) {
		httpx.Validation(c, map[string]string{"to": "tanggal akhir harus sesudah tanggal awal"})
		return from, to, false
	}
	return from, to, true
}
