package reporting

import (
	"context"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

type PaymentTotal struct {
	Method   string    `json:"method"`
	AmountRp num.Money `json:"amount_rp"`
}

type DailySales struct {
	Date             string    `json:"date"`
	TransactionCount int64     `json:"transaction_count"`
	GrossRp          num.Money `json:"gross_rp"`
	ReturnRp         num.Money `json:"return_rp"`
	TotalRp          num.Money `json:"total_rp"` // bersih; bisa negatif
}

type SalesReport struct {
	From             string         `json:"from"`
	To               string         `json:"to"`
	TransactionCount int64          `json:"transaction_count"`
	GrossRp          num.Money      `json:"gross_rp"`
	ReturnRp         num.Money      `json:"return_rp"`
	TotalRp          num.Money      `json:"total_rp"`
	PaymentBreakdown []PaymentTotal `json:"payment_breakdown"`
	Daily            []DailySales   `json:"daily"`
}

// ProfitLines: gross = revenue - cogs; net_after = gross - barang rusak +
// selisih koreksi pembelian - biaya dari laci. Biaya di luar laci tidak ada.
type ProfitLines struct {
	RevenueRp          num.Money `json:"revenue_rp"`
	CogsRp             num.Money `json:"cogs_rp"`
	GrossProfitRp      num.Money `json:"gross_profit_rp"`
	DamagedLossRp      num.Money `json:"damaged_loss_rp"`
	PurchaseVarianceRp num.Money `json:"purchase_variance_rp"` // positif = untung
	ExpenseRp          num.Money `json:"expense_rp"`
	NetAfterRp         num.Money `json:"net_after_rp"`
}

type DailyProfit struct {
	Date string `json:"date"`
	ProfitLines
}

type ProfitReport struct {
	From string `json:"from"`
	To   string `json:"to"`
	ProfitLines
	Daily []DailyProfit `json:"daily"`
}

func (a *ProfitLines) add(b ProfitLines) {
	a.RevenueRp += b.RevenueRp
	a.CogsRp += b.CogsRp
	a.GrossProfitRp += b.GrossProfitRp
	a.DamagedLossRp += b.DamagedLossRp
	a.PurchaseVarianceRp += b.PurchaseVarianceRp
	a.ExpenseRp += b.ExpenseRp
	a.NetAfterRp += b.NetAfterRp
}

type dailyRow struct {
	date                                          string
	count                                         int64
	gross, returns, cogs, loss, variance, expense num.Money
}

func (d dailyRow) profit() ProfitLines {
	p := ProfitLines{RevenueRp: d.gross - d.returns, CogsRp: d.cogs, DamagedLossRp: d.loss, PurchaseVarianceRp: d.variance, ExpenseRp: d.expense}
	p.GrossProfitRp = p.RevenueRp - p.CogsRp
	p.NetAfterRp = p.GrossProfitRp - p.DamagedLossRp + p.PurchaseVarianceRp - p.ExpenseRp
	return p
}

// daily menjumlah tiap dokumen pada tanggal bisnis dokumen itu sendiri, jadi
// retur dan koreksi tidak mengubah laporan hari penjualan atau pembeliannya.
func daily(ctx context.Context, tx pgx.Tx, p period) ([]dailyRow, error) {
	rows, err := tx.Query(ctx, `SELECT to_char(posted_at AT TIME ZONE $3, 'YYYY-MM-DD'), sum(n)::bigint, sum(gross)::bigint,
		sum(returns)::bigint, sum(cogs)::bigint, sum(loss)::bigint, sum(variance)::bigint, sum(expense)::bigint
		FROM (
			SELECT posted_at, 1 AS n, total_rp AS gross, 0 AS returns, cogs_rp AS cogs, 0 AS loss, 0 AS variance, 0 AS expense FROM sales
			UNION ALL SELECT posted_at,0,0,total_rp,-cogs_rp,loss_rp,0,0 FROM sale_returns
			UNION ALL SELECT posted_at,0,0,0,0,0,refund_rp-stock_value_rp,0 FROM purchase_returns
			UNION ALL SELECT posted_at,0,0,0,0,0,inventory_delta_rp-delta_rp,0 FROM purchase_corrections
			UNION ALL SELECT posted_at,0,0,0,0,0,0,CASE direction WHEN 'OUT' THEN amount_rp ELSE -amount_rp END
				FROM cash_entries WHERE kind='EXPENSE'
		) t WHERE posted_at >= $1 AND posted_at < $2 GROUP BY 1 ORDER BY 1`, p.start, p.end, p.zone)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (d dailyRow, err error) {
		err = r.Scan(&d.date, &d.count, &d.gross, &d.returns, &d.cogs, &d.loss, &d.variance, &d.expense)
		return d, err
	})
}

// @Summary     Omzet, jumlah transaksi dan rincian pembayaran
// @Description total_rp dan rincian pembayaran sudah dikurangi retur.
// @Tags        reports
// @Produce     json,text/csv
// @Param       from   query    string true  "YYYY-MM-DD, zona toko"
// @Param       to     query    string true  "YYYY-MM-DD, inklusif"
// @Param       format query    string false "json atau csv"
// @Success     200    {object} object{data=SalesReport}
// @Failure     422    {object} httpx.ErrorEnvelope
// @Router      /api/v1/reports/sales [get]
func (h *handler) sales(c *gin.Context) {
	asCSV, err := wantsCSV(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	out := SalesReport{PaymentBreakdown: []PaymentTotal{}, Daily: []DailySales{}}
	err = h.snapshot(c, func(ctx context.Context, tx pgx.Tx) error {
		p, err := readPeriod(ctx, tx, c)
		if err != nil {
			return err
		}
		out.From, out.To = p.from, p.to
		days, err := daily(ctx, tx, p)
		if err != nil {
			return err
		}
		for _, d := range days {
			if d.count == 0 && d.returns == 0 {
				continue
			}
			out.Daily = append(out.Daily, DailySales{d.date, d.count, d.gross, d.returns, d.gross - d.returns})
			out.TransactionCount += d.count
			out.GrossRp += d.gross
			out.ReturnRp += d.returns
		}
		out.TotalRp = out.GrossRp - out.ReturnRp
		rows, err := tx.Query(ctx, `SELECT method, sum(amount)::bigint FROM (
				SELECT p.method, p.amount_rp AS amount FROM sale_payments p JOIN sales s ON s.id=p.sale_id
					WHERE s.posted_at >= $1 AND s.posted_at < $2
				UNION ALL SELECT p.method, -p.amount_rp FROM sale_return_payments p JOIN sale_returns r ON r.id=p.return_id
					WHERE r.posted_at >= $1 AND r.posted_at < $2
			) t GROUP BY method ORDER BY method`, p.start, p.end)
		if err != nil {
			return err
		}
		out.PaymentBreakdown, err = pgx.CollectRows(rows, pgx.RowToStructByPos[PaymentTotal])
		return err
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if !asCSV {
		httpx.Data(c, http.StatusOK, out)
		return
	}
	var rows [][]string
	for _, d := range out.Daily {
		rows = append(rows, []string{d.Date, strconv.FormatInt(d.TransactionCount, 10), d.TotalRp.String(), d.GrossRp.String(), d.ReturnRp.String()})
	}
	writeCSV(c, "penjualan", []string{"date", "transaction_count", "total_rp", "gross_rp", "return_rp"}, rows)
}

// @Summary     Omzet, HPP dan laba
// @Description Bersih setelah retur. net_after_rp tidak memuat biaya di luar laci.
// @Tags        reports
// @Produce     json,text/csv
// @Param       from   query    string true  "YYYY-MM-DD, zona toko"
// @Param       to     query    string true  "YYYY-MM-DD, inklusif"
// @Param       format query    string false "json atau csv"
// @Success     200    {object} object{data=ProfitReport}
// @Router      /api/v1/reports/profit [get]
func (h *handler) profit(c *gin.Context) {
	asCSV, err := wantsCSV(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	out := ProfitReport{Daily: []DailyProfit{}}
	err = h.snapshot(c, func(ctx context.Context, tx pgx.Tx) error {
		p, err := readPeriod(ctx, tx, c)
		if err != nil {
			return err
		}
		out.From, out.To = p.from, p.to
		days, err := daily(ctx, tx, p)
		if err != nil {
			return err
		}
		for _, d := range days {
			line := d.profit()
			// Hari yang hanya berisi setor bank atau dokumen bernilai nol dilewati.
			if d.count == 0 && line == (ProfitLines{}) {
				continue
			}
			out.Daily = append(out.Daily, DailyProfit{d.date, line})
			out.add(line)
		}
		return nil
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if !asCSV {
		httpx.Data(c, http.StatusOK, out)
		return
	}
	var rows [][]string
	for _, d := range out.Daily {
		rows = append(rows, []string{d.Date, d.RevenueRp.String(), d.CogsRp.String(), d.GrossProfitRp.String(),
			d.DamagedLossRp.String(), d.PurchaseVarianceRp.String(), d.ExpenseRp.String(), d.NetAfterRp.String()})
	}
	writeCSV(c, "laba-kotor", []string{"date", "revenue_rp", "cogs_rp", "gross_profit_rp",
		"damaged_loss_rp", "purchase_variance_rp", "expense_rp", "net_after_rp"}, rows)
}
