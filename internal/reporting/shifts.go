package reporting

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

type Shift struct {
	ID             uuid.UUID  `json:"id"`
	RegisterCode   string     `json:"register_code"`
	CashierID      uuid.UUID  `json:"cashier_id"`
	CashierName    string     `json:"cashier_name"`
	Status         string     `json:"status"`
	OpenedAt       time.Time  `json:"opened_at"`
	ClosedAt       *time.Time `json:"closed_at"`
	OpeningCashRp  num.Money  `json:"opening_cash_rp"`
	ExpectedCashRp num.Money  `json:"expected_cash_rp"`
	ActualCashRp   *num.Money `json:"actual_cash_rp"`
	VarianceRp     *num.Money `json:"variance_rp"`
	CloseNote      *string    `json:"close_note"`
}

// posted_at adalah alias agar daftar memakai paging transaksi yang sama.
const shiftQuery = `SELECT t.id,t.code,t.user_id,t.display_name,t.status,t.posted_at,t.closed_at,t.opening_cash_rp,
	t.expected,t.actual_cash_rp,t.variance_rp,t.close_note
	FROM (SELECT s.*, s.opened_at AS posted_at, r.code, u.display_name,
		coalesce(s.expected_cash_rp, (s.opening_cash_rp + coalesce((SELECT sum(CASE m.direction WHEN 'IN' THEN m.amount_rp ELSE -m.amount_rp END)
			FROM cash_movements m WHERE m.cashier_session_id=s.id),0))::bigint) AS expected
		FROM cashier_sessions s JOIN registers r ON r.id=s.register_id JOIN users u ON u.id=s.user_id) t`

func scanShift(row pgx.Row) (s Shift, err error) {
	err = row.Scan(&s.ID, &s.RegisterCode, &s.CashierID, &s.CashierName, &s.Status, &s.OpenedAt, &s.ClosedAt,
		&s.OpeningCashRp, &s.ExpectedCashRp, &s.ActualCashRp, &s.VarianceRp, &s.CloseNote)
	return s, err
}

func optionalMoney(m *num.Money) string {
	if m == nil {
		return ""
	}
	return m.String()
}

// @Summary     Rekonsiliasi shift, terbaru dulu
// @Description from/to opsional, menyaring tanggal buka shift.
// @Tags        reports
// @Produce     json,text/csv
// @Param       from   query    string false "YYYY-MM-DD"
// @Param       to     query    string false "YYYY-MM-DD"
// @Param       format query    string false "json atau csv"
// @Param       cursor query    string false "Cursor"
// @Param       limit  query    int    false "1-100"
// @Success     200    {object} object{data=[]Shift,meta=httpx.Meta}
// @Router      /api/v1/reports/shifts [get]
func (h *handler) shifts(c *gin.Context) {
	asCSV, err := wantsCSV(c)
	filter := &db.Filter{}
	if err == nil && (c.Query("from") != "" || c.Query("to") != "") {
		err = h.snapshot(c, func(ctx context.Context, tx pgx.Tx) error {
			p, err := readPeriod(ctx, tx, c)
			if err != nil {
				return err
			}
			filter.Add("t.posted_at >= ?", p.start)
			filter.Add("t.posted_at < ?", p.end)
			return nil
		})
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if !asCSV {
		db.ListNewest(c, h.d.Pool, shiftQuery, filter, scanShift, func(s Shift) (time.Time, uuid.UUID) { return s.OpenedAt, s.ID })
		return
	}
	rows, err := h.d.Pool.Query(c.Request.Context(), shiftQuery+filter.Where()+` ORDER BY t.posted_at DESC, t.id DESC`, filter.Args...)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Shift, error) { return scanShift(r) })
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	out := make([][]string, 0, len(items))
	for _, s := range items {
		closed, note := "", ""
		if s.ClosedAt != nil {
			closed = s.ClosedAt.UTC().Format(time.RFC3339)
		}
		if s.CloseNote != nil {
			note = CSVSafe(*s.CloseNote)
		}
		out = append(out, []string{s.ID.String(), CSVSafe(s.RegisterCode), CSVSafe(s.CashierName), s.Status,
			s.OpenedAt.UTC().Format(time.RFC3339), closed, s.OpeningCashRp.String(), s.ExpectedCashRp.String(),
			optionalMoney(s.ActualCashRp), optionalMoney(s.VarianceRp), note})
	}
	writeCSV(c, "shift", []string{"id", "register_code", "cashier_name", "status", "opened_at", "closed_at",
		"opening_cash_rp", "expected_cash_rp", "actual_cash_rp", "variance_rp", "close_note"}, out)
}

// AuditEntry sengaja tanpa data before/after.
type AuditEntry struct {
	ID         uuid.UUID  `json:"id"`
	ActorID    *uuid.UUID `json:"actor_id"`
	Action     string     `json:"action"`
	EntityType string     `json:"entity_type"`
	EntityID   *uuid.UUID `json:"entity_id"`
	RequestID  string     `json:"request_id"`
	Reason     *string    `json:"reason"`
	CreatedAt  time.Time  `json:"created_at"`
}

const auditQuery = `SELECT t.id,t.actor_id,t.action,t.entity_type,t.entity_id,t.request_id,t.reason,t.posted_at
	FROM (SELECT *, created_at AS posted_at FROM audit_logs) t`

// @Summary  Jejak audit, terbaru dulu
// @Tags     reports
// @Produce  json
// @Param    entity_type query    string false "Jenis entitas"
// @Param    entity_id   query    string false "ID entitas"
// @Param    cursor      query    string false "Cursor"
// @Param    limit       query    int    false "1-100"
// @Success  200         {object} object{data=[]AuditEntry,meta=httpx.Meta}
// @Router   /api/v1/audit-logs [get]
func (h *handler) auditLogs(c *gin.Context) {
	filter := &db.Filter{}
	if entity := c.Query("entity_type"); entity != "" {
		filter.Add("t.entity_type = ?", entity)
	}
	if raw := c.Query("entity_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			httpx.Fail(c, httpx.Invalid("entity_id", "bukan UUID"))
			return
		}
		filter.Add("t.entity_id = ?", id)
	}
	db.ListNewest(c, h.d.Pool, auditQuery, filter,
		func(row pgx.Row) (e AuditEntry, err error) {
			err = row.Scan(&e.ID, &e.ActorID, &e.Action, &e.EntityType, &e.EntityID, &e.RequestID, &e.Reason, &e.CreatedAt)
			return e, err
		},
		func(e AuditEntry) (time.Time, uuid.UUID) { return e.CreatedAt, e.ID })
}
