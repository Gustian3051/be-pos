package audit

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Logger struct {
	db  *pgxpool.Pool
	log *slog.Logger
}

func New(db *pgxpool.Pool, log *slog.Logger) *Logger { return &Logger{db: db, log: log} }

func (l *Logger) Write(ctx context.Context, storeID, actorID, deviceID, action, objectType, objectID string, before, after any, reason, requestID string) {
	// Audit tetap ditulis walau klien sudah memutus koneksi.
	ctx = context.WithoutCancel(ctx)
	beforeJSON, _ := json.Marshal(before)
	afterJSON, _ := json.Marshal(after)
	_, err := l.db.Exec(ctx, `INSERT INTO audit_logs
		(store_id, actor_id, device_id, action, object_type, object_id, before_data, after_data, reason, request_id)
		VALUES (NULLIF($1,'')::uuid,NULLIF($2,'')::uuid,NULLIF($3,'')::uuid,$4,$5,NULLIF($6,'')::uuid,$7,$8,$9,$10)`,
		storeID, actorID, deviceID, action, objectType, objectID, beforeJSON, afterJSON, reason, requestID)
	if err != nil {
		l.log.Error("audit_write_failed", "error", err, "action", action, "object_type", objectType, "object_id", objectID)
	}
}
