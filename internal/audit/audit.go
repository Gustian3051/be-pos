// Package audit menulis jejak append-only di transaksi yang sama dengan
// perubahan bisnisnya.
package audit

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/platform/httpx"
)

// Event tidak boleh memuat password, token, atau secret.
type Event struct {
	ActorID    *uuid.UUID
	Action     string
	EntityType string
	EntityID   *uuid.UUID
	Before     any
	After      any
	Reason     string
}

func encode(v any) (*string, error) {
	if v == nil {
		return nil, nil
	}
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	s := string(data)
	return &s, nil
}

func Append(ctx context.Context, tx pgx.Tx, e Event) error {
	before, err := encode(e.Before)
	if err != nil {
		return err
	}
	after, err := encode(e.After)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_logs(actor_id,action,entity_type,entity_id,request_id,before_data,after_data,reason)
		VALUES($1,$2,$3,$4,$5,$6::jsonb,$7::jsonb,NULLIF($8,''))`,
		e.ActorID, e.Action, e.EntityType, e.EntityID, httpx.RequestIDFrom(ctx), before, after, e.Reason)
	return err
}
