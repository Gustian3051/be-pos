// Package idempotency membuat posting uang/stok aman untuk diulang.
package idempotency

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"regexp"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
)

type Request struct {
	ActorID   uuid.UUID
	Operation string
	Key       string
	Hash      []byte
}

type Result struct {
	Status     int
	Body       any // dibungkus {"data": ...}
	ResourceID *uuid.UUID
}

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{16,128}$`)

// FromHTTP mengambil header Idempotency-Key. body adalah hasil decode, sehingga
// perbedaan spasi atau urutan field tidak dianggap permintaan lain.
func FromHTTP(c *gin.Context, actorID uuid.UUID, operation string, body any) (Request, error) {
	key := c.GetHeader("Idempotency-Key")
	if !keyPattern.MatchString(key) {
		return Request{}, httpx.Invalid("Idempotency-Key", "wajib, 16-128 karakter huruf, angka atau . _ : -")
	}
	canonical, err := json.Marshal(body)
	if err != nil {
		return Request{}, err
	}
	sum := sha256.Sum256(append([]byte(c.Request.URL.Path+"\n"), canonical...))
	return Request{ActorID: actorID, Operation: operation, Key: key, Hash: sum[:]}, nil
}

// Run menjalankan fn sekali per key. Klaim disisipkan di transaksi bisnis,
// sehingga request kembar menunggu lalu menerima respons yang sama, dan
// rollback tidak menyisakan apa pun.
func Run(ctx context.Context, pool *pgxpool.Pool, r Request, fn func(pgx.Tx) (Result, error)) (status int, body []byte, err error) {
	err = db.InTx(ctx, pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO idempotency_keys(actor_id,operation,key,request_hash)
			VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, r.ActorID, r.Operation, r.Key, r.Hash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var hash []byte
			var stored string
			if err := tx.QueryRow(ctx, `SELECT request_hash,response_status,response_body FROM idempotency_keys
				WHERE actor_id=$1 AND operation=$2 AND key=$3`, r.ActorID, r.Operation, r.Key).Scan(&hash, &status, &stored); err != nil {
				return err
			}
			if !bytes.Equal(hash, r.Hash) {
				return httpx.Conflict("IDEMPOTENCY_CONFLICT", "Idempotency-Key sudah dipakai untuk permintaan lain.")
			}
			body = []byte(stored)
			return nil
		}
		result, err := fn(tx)
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(map[string]any{"data": result.Body})
		if err != nil {
			return err
		}
		status, body = result.Status, encoded
		_, err = tx.Exec(ctx, `UPDATE idempotency_keys SET response_status=$4,response_body=$5,resource_id=$6
			WHERE actor_id=$1 AND operation=$2 AND key=$3`, r.ActorID, r.Operation, r.Key, status, string(encoded), result.ResourceID)
		return err
	})
	if err != nil {
		return 0, nil, err
	}
	return status, body, nil
}

// Write mengirim respons yang dikembalikan Run.
func Write(c *gin.Context, status int, body []byte) {
	if status == 0 {
		status = http.StatusOK
	}
	c.Data(status, "application/json; charset=utf-8", body)
}
