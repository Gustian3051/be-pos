package reporting

import (
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/settings"
)

type handler struct{ d httpx.Deps }

// Register memasang route laporan di bawah rg yang sudah terautentikasi.
func Register(rg *gin.RouterGroup, d httpx.Deps) {
	h := &handler{d}
	rg.GET("/reports/sales", auth.Require("reports.sales"), h.sales)
	rg.GET("/reports/profit", auth.Require("reports.cost"), h.profit)
	rg.GET("/reports/stock", auth.Require("reports.stock"), h.stock)
	rg.GET("/reports/shifts", auth.Require("cashier.emergency_close"), h.shifts)
	rg.GET("/audit-logs", auth.Require("audit.read"), h.auditLogs)
}

func wantsCSV(c *gin.Context) (bool, error) {
	switch c.DefaultQuery("format", "json") {
	case "json":
		return false, nil
	case "csv":
		return true, nil
	}
	return false, httpx.Invalid("format", "json atau csv")
}

// writeCSV menulis berkas UTF-8; kolom teks harus sudah lewat CSVSafe.
func writeCSV(c *gin.Context, name string, header []string, rows [][]string) {
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.csv"`, name))
	c.Status(http.StatusOK)
	w := csv.NewWriter(c.Writer)
	_ = w.Write(header)
	_ = w.WriteAll(rows)
}

// snapshot menjalankan seluruh query laporan pada satu keadaan data.
func (h *handler) snapshot(c *gin.Context, fn func(context.Context, pgx.Tx) error) error {
	ctx := c.Request.Context()
	return db.InTx(ctx, h.d.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly},
		func(tx pgx.Tx) error { return fn(ctx, tx) })
}

type period struct {
	from, to   string
	start, end time.Time
	zone       string
}

func readPeriod(ctx context.Context, tx pgx.Tx, c *gin.Context) (period, error) {
	policy, err := settings.ReadPolicy(ctx, tx)
	if err != nil {
		return period{}, err
	}
	location, err := time.LoadLocation(policy.Timezone)
	if err != nil {
		return period{}, err
	}
	p := period{from: c.Query("from"), to: c.Query("to"), zone: policy.Timezone}
	p.start, p.end, err = DayRange(p.from, p.to, location)
	return p, err
}

// ---------------------------------------------------------------- Stok

// @Summary     Stok saat ini
// @Description Tanpa filter tanggal. Nilai hanya untuk reports.cost. CSV memuat semua produk.
// @Tags        reports
// @Produce     json,text/csv
// @Param       low_stock query    bool   false "Hanya stok minimum"
// @Param       format    query    string false "json atau csv"
// @Param       cursor    query    string false "Cursor"
// @Param       limit     query    int    false "1-100"
// @Success     200       {object} object{data=[]inventory.Balance,meta=httpx.Meta}
// @Router      /api/v1/reports/stock [get]
func (h *handler) stock(c *gin.Context) {
	asCSV, err := wantsCSV(c)
	if err == nil && (c.Query("from") != "" || c.Query("to") != "") {
		err = httpx.Invalid("from", "laporan stok hanya keadaan saat ini")
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	parts, limit, err := httpx.Page(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	filter := &db.Filter{}
	// Barang nonaktif yang masih ada di rak tetap bernilai (BR-12).
	filter.Raw("(t.is_active OR i.base_qty > 0)")
	if c.Query("low_stock") == "true" {
		filter.Raw("t.is_active AND i.base_qty <= t.minimum_base_qty")
	}
	if parts != nil && !asCSV {
		var id uuid.UUID
		if len(parts) == 2 {
			id, err = uuid.Parse(parts[1])
		}
		if len(parts) != 2 || err != nil {
			httpx.Fail(c, httpx.BadCursor())
			return
		}
		n := len(filter.Args)
		filter.Args = append(filter.Args, parts[0], id)
		filter.Raw(fmt.Sprintf("(lower(t.name), t.id) > (lower($%d), $%d)", n+1, n+2))
	}
	withCost := auth.From(c).Has("reports.cost")
	var items []inventory.Balance
	err = h.snapshot(c, func(ctx context.Context, tx pgx.Tx) error {
		suffix := filter.Where() + " ORDER BY lower(t.name), t.id"
		args := filter.Args
		if !asCSV {
			args = append(args[:len(args):len(args)], limit+1)
			suffix += fmt.Sprintf(" LIMIT $%d", len(args))
		}
		items, err = inventory.Balances(ctx, tx, suffix, args, withCost)
		return err
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if !asCSV {
		var next *string
		if len(items) > limit {
			items = items[:limit]
			cursor := httpx.EncodeCursor(c, items[limit-1].Name, items[limit-1].ProductID.String())
			next = &cursor
		}
		httpx.List(c, items, next, limit)
		return
	}
	header := []string{"sku", "name", "base_qty", "base_unit", "low_stock", "buckets"}
	if withCost {
		header = append(header, "value_rp")
	}
	rows := make([][]string, 0, len(items))
	for _, b := range items {
		buckets := make([]string, len(b.Buckets))
		for i, bucket := range b.Buckets {
			buckets[i] = fmt.Sprintf("%s: %d", bucket.UnitName, bucket.Quantity)
		}
		row := []string{CSVSafe(b.SKU), CSVSafe(b.Name), b.BaseQty.String(), CSVSafe(b.BaseUnit),
			strconv.FormatBool(b.LowStock), CSVSafe(strings.Join(buckets, "; "))}
		if withCost {
			row = append(row, b.ValueRp.String())
		}
		rows = append(rows, row)
	}
	writeCSV(c, "stok", header, rows)
}
