package cashier

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/idempotency"
	"github.com/pos/backend/internal/platform/num"
)

// Arah tiap jenis kas manual. Hanya EXPENSE yang mengurangi laba.
var entryDirections = map[string]string{
	"EXPENSE": "OUT", "BANK_DEPOSIT": "OUT", "OWNER_DRAW": "OUT", "CAPITAL_IN": "IN",
}

type Entry struct {
	ID               uuid.UUID  `json:"id"`
	Number           string     `json:"number"`
	CashierSessionID uuid.UUID  `json:"cashier_session_id"`
	Kind             string     `json:"kind"`
	Direction        string     `json:"direction"`
	AmountRp         num.Money  `json:"amount_rp"`
	Note             string     `json:"note"`
	ActorName        string     `json:"actor_name"`
	PostedAt         time.Time  `json:"posted_at"`
	ReversesID       *uuid.UUID `json:"reverses_id"`
	Reversed         bool       `json:"reversed"`
}

const entryQuery = `SELECT e.id,e.number,e.cashier_session_id,e.kind,e.direction,e.amount_rp,e.note,e.actor_name_snapshot,
	e.posted_at,e.reverses_id,EXISTS(SELECT 1 FROM cash_entries r WHERE r.reverses_id=e.id) FROM cash_entries e`

func scanEntry(row pgx.Row) (e Entry, err error) {
	err = row.Scan(&e.ID, &e.Number, &e.CashierSessionID, &e.Kind, &e.Direction, &e.AmountRp, &e.Note, &e.ActorName,
		&e.PostedAt, &e.ReversesID, &e.Reversed)
	return e, err
}

type EntryRequest struct {
	CashierSessionID uuid.UUID  `json:"cashier_session_id"`
	Kind             string     `json:"kind"`
	AmountRp         *num.Money `json:"amount_rp"`
	Note             string     `json:"note"`
}

type ReverseRequest struct {
	Note string `json:"note"`
}

// writeEntry menulis entri, mutasi kas dan audit; shift sudah terkunci.
func (h *handler) writeEntry(ctx context.Context, tx pgx.Tx, actor auth.Actor, e Entry) (idempotency.Result, error) {
	var none idempotency.Result
	if e.Direction == "OUT" {
		if err := RequireCash(ctx, tx, e.CashierSessionID, e.AmountRp); err != nil {
			return none, err
		}
	}
	var sequence int64
	if err := tx.QueryRow(ctx, `SELECT nextval('cash_entry_number_seq')`).Scan(&sequence); err != nil {
		return none, err
	}
	e.ID, e.Number = uuid.New(), fmt.Sprintf("KS-%06d", sequence)
	e.ActorName, e.PostedAt = actor.DisplayName, h.d.Clock.Now()
	if _, err := tx.Exec(ctx, `INSERT INTO cash_entries(id,number,cashier_session_id,kind,direction,amount_rp,note,actor_id,
		actor_name_snapshot,posted_at,reverses_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		e.ID, e.Number, e.CashierSessionID, e.Kind, e.Direction, e.AmountRp, e.Note, actor.UserID, e.ActorName, e.PostedAt, e.ReversesID); err != nil {
		return none, err
	}
	if err := Record(ctx, tx, Movement{SessionID: e.CashierSessionID, SourceID: e.ID, ActorID: actor.UserID,
		Direction: e.Direction, SourceType: "CASH_ENTRY", Amount: e.AmountRp}); err != nil {
		return none, err
	}
	action := "cash.post"
	if e.ReversesID != nil {
		action = "cash.reverse"
	}
	if err := audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: action, EntityType: "cash_entry",
		EntityID: &e.ID, After: e, Reason: e.Note}); err != nil {
		return none, err
	}
	return idempotency.Result{Status: http.StatusCreated, Body: e, ResourceID: &e.ID}, nil
}

// @Summary  Catat kas masuk atau keluar pada shift terbuka
// @Tags     cashier
// @Accept   json
// @Produce  json
// @Param    Idempotency-Key header   string       true "Key"
// @Param    body            body     EntryRequest true "kind: EXPENSE, BANK_DEPOSIT, OWNER_DRAW, CAPITAL_IN"
// @Success  201             {object} object{data=Entry}
// @Failure  409             {object} httpx.ErrorEnvelope
// @Failure  422             {object} httpx.ErrorEnvelope
// @Security CSRFToken
// @Router   /api/v1/cash-entries [post]
func (h *handler) createEntry(c *gin.Context) {
	var in EntryRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	actor := auth.From(c)
	request, err := idempotency.FromHTTP(c, actor.UserID, "cash.post", in)
	direction, known := entryDirections[in.Kind]
	var note string
	if err == nil && !known {
		err = httpx.Invalid("kind", "EXPENSE, BANK_DEPOSIT, OWNER_DRAW atau CAPITAL_IN")
	}
	if err == nil && (in.AmountRp == nil || *in.AmountRp <= 0) {
		err = httpx.Invalid("amount_rp", "harus lebih dari 0")
	}
	if err == nil {
		note, err = httpx.Text("note", in.Note, 500)
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	status, body, err := idempotency.Run(ctx, h.d.Pool, request, func(tx pgx.Tx) (idempotency.Result, error) {
		if _, err := LockAnyOpenSession(ctx, tx, in.CashierSessionID); err != nil {
			return idempotency.Result{}, err
		}
		return h.writeEntry(ctx, tx, actor, Entry{CashierSessionID: in.CashierSessionID, Kind: in.Kind,
			Direction: direction, AmountRp: *in.AmountRp, Note: note})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	idempotency.Write(c, status, body)
}

// @Summary     Batalkan catatan kas dengan catatan pembalik
// @Description Sekali saja, dan hanya selama shiftnya masih terbuka.
// @Tags        cashier
// @Accept      json
// @Produce     json
// @Param       id              path     string         true "ID catatan"
// @Param       Idempotency-Key header   string         true "Key"
// @Param       body            body     ReverseRequest true "Alasan"
// @Success     201             {object} object{data=Entry}
// @Failure     409             {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/cash-entries/{id}/reverse [post]
func (h *handler) reverseEntry(c *gin.Context) {
	id, err := httpx.ID(c, "id")
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in ReverseRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	actor := auth.From(c)
	request, err := idempotency.FromHTTP(c, actor.UserID, "cash.reverse", in)
	var note string
	if err == nil {
		note, err = httpx.Text("note", in.Note, 500)
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	status, body, err := idempotency.Run(ctx, h.d.Pool, request, func(tx pgx.Tx) (idempotency.Result, error) {
		var none idempotency.Result
		original, err := scanEntry(tx.QueryRow(ctx, entryQuery+` WHERE e.id=$1`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return none, httpx.NotFound()
		}
		if err != nil {
			return none, err
		}
		if original.ReversesID != nil {
			return none, httpx.Invalid("id", "catatan pembalik tidak bisa dibatalkan")
		}
		if _, err := LockAnyOpenSession(ctx, tx, original.CashierSessionID); err != nil {
			return none, err
		}
		// Dibaca ulang setelah lock: pembatalan lain mungkin baru saja commit.
		var reversed bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cash_entries WHERE reverses_id=$1)`, id).Scan(&reversed); err != nil {
			return none, err
		}
		if reversed {
			return none, httpx.Conflict("ALREADY_REVERSED", "Catatan ini sudah dibatalkan.")
		}
		direction := "IN"
		if original.Direction == "IN" {
			direction = "OUT"
		}
		return h.writeEntry(ctx, tx, actor, Entry{CashierSessionID: original.CashierSessionID, Kind: original.Kind,
			Direction: direction, AmountRp: original.AmountRp, Note: note, ReversesID: &id})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	idempotency.Write(c, status, body)
}

// @Summary  Catatan kas manual satu shift, urut waktu
// @Tags     cashier
// @Produce  json
// @Param    cashier_session_id query    string true "Shift"
// @Success  200                {object} object{data=[]Entry}
// @Failure  404                {object} httpx.ErrorEnvelope
// @Router   /api/v1/cash-entries [get]
func (h *handler) listEntries(c *gin.Context) {
	id, err := uuid.Parse(c.Query("cashier_session_id"))
	if err != nil {
		httpx.Fail(c, httpx.Invalid("cashier_session_id", "wajib, UUID"))
		return
	}
	ctx := c.Request.Context()
	actor := auth.From(c)
	if err := h.canSeeEntries(ctx, h.d.Pool, actor, id); err != nil {
		httpx.Fail(c, err)
		return
	}
	rows, err := h.d.Pool.Query(ctx, entryQuery+` WHERE e.cashier_session_id=$1 ORDER BY e.posted_at,e.number`, id)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Entry, error) { return scanEntry(r) })
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	if list == nil {
		list = []Entry{}
	}
	httpx.Data(c, http.StatusOK, list)
}

func (h *handler) canSeeEntries(ctx context.Context, q db.Querier, actor auth.Actor, sessionID uuid.UUID) error {
	var owner uuid.UUID
	err := q.QueryRow(ctx, `SELECT user_id FROM cashier_sessions WHERE id=$1`, sessionID).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && owner != actor.UserID && !actor.Has("cash.record") && !actor.Has("cashier.emergency_close")) {
		return httpx.NotFound()
	}
	return err
}
